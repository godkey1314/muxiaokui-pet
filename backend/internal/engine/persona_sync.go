package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"muxiaokui-companion/internal/protocol"
)

const settingKeyPendingDSHPersonas = "pending_dsh_personas_json"

type pendingDSHPersona struct {
	Name     string `json:"name"`
	Content  string `json:"content"`
	Activate bool   `json:"activate"`
}

// personaStageStore serializes pending_dsh_personas_json read-modify-write across offline imports
// and OnDSHReady flushes under its own dedicated mutex.
type personaStageStore struct {
	mu    sync.Mutex
	store SessionPointerStore
}

func (p *personaStageStore) read(ctx context.Context) []pendingDSHPersona {
	if p.store == nil {
		return nil
	}
	raw, ok, err := p.store.GetSetting(ctx, settingKeyPendingDSHPersonas)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	var list []pendingDSHPersona
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	out := make([]pendingDSHPersona, 0, len(list))
	for _, item := range list {
		if strings.TrimSpace(item.Name) != "" && strings.TrimSpace(item.Content) != "" {
			out = append(out, item)
		}
	}
	return out
}

func (p *personaStageStore) stage(ctx context.Context, cleanName, cleanContent string, activate bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	pending := p.read(ctx)
	updated := false
	for i := range pending {
		if strings.EqualFold(pending[i].Name, cleanName) {
			pending[i].Name = cleanName
			pending[i].Content = cleanContent
			pending[i].Activate = activate || pending[i].Activate
			updated = true
			break
		}
	}
	if !updated {
		pending = append(pending, pendingDSHPersona{
			Name:     cleanName,
			Content:  cleanContent,
			Activate: activate,
		})
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return fmt.Errorf("marshal pending dsh personas: %w", err)
	}
	if err := p.store.SetSetting(ctx, settingKeyPendingDSHPersonas, string(raw)); err != nil {
		return fmt.Errorf("persist pending dsh personas: %w", err)
	}
	return nil
}

func (p *personaStageStore) flush(ctx context.Context, client dshPersonaClient) error {
	if p.store == nil || client == nil {
		return nil
	}
	p.mu.Lock()
	snapshot := p.read(ctx)
	p.mu.Unlock()
	if len(snapshot) == 0 {
		return nil
	}

	flushed := make(map[string]string, len(snapshot))
	var firstErr error
	for _, item := range snapshot {
		if err := client.UpsertPersona(ctx, item.Name, item.Content, item.Activate); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		flushed[strings.ToLower(strings.TrimSpace(item.Name))] = item.Content
	}
	if len(flushed) == 0 {
		return firstErr
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	latest := p.read(ctx)
	remaining := make([]pendingDSHPersona, 0, len(latest))
	for _, item := range latest {
		key := strings.ToLower(strings.TrimSpace(item.Name))
		if content, ok := flushed[key]; ok && content == item.Content {
			continue
		}
		remaining = append(remaining, item)
	}
	if len(remaining) == 0 {
		_ = p.store.SetSetting(ctx, settingKeyPendingDSHPersonas, "")
	} else if raw, err := json.Marshal(remaining); err == nil {
		_ = p.store.SetSetting(ctx, settingKeyPendingDSHPersonas, string(raw))
	}
	return firstErr
}

// ListPersonas reports DSH installation/readiness state and merges live DSH `soul-md` cards with any
// locally staged offline personas so Studio export and bundle flows always see accurate state.
func (s *ChatService) ListPersonas(ctx context.Context) protocol.DSHPersonaListResponse {
	st := s.Status(ctx)
	resp := protocol.DSHPersonaListResponse{
		DSHInstalled: !st.RuntimeMissing,
		DSHReady:     st.State == "ready",
		Cards:        []protocol.DSHPersonaCardView{},
	}

	byName := make(map[string]protocol.DSHPersonaCardView)
	if st.State == "ready" && s.host != nil {
		if client, ok := s.host.Client().(dshPersonaClient); ok && client != nil {
			if active, cards, err := client.ListPersonas(ctx); err == nil {
				resp.Active = active
				for _, c := range cards {
					byName[strings.ToLower(c.Name)] = c
				}
			}
		}
	}

	for _, staged := range s.readPendingPersonas(ctx) {
		key := strings.ToLower(strings.TrimSpace(staged.Name))
		if key == "" {
			continue
		}
		if _, exists := byName[key]; !exists {
			isAct := staged.Activate && resp.Active == ""
			if isAct {
				resp.Active = staged.Name
			}
			byName[key] = protocol.DSHPersonaCardView{
				Name:    staged.Name,
				Content: staged.Content,
				Active:  isAct,
				Staged:  true,
			}
		}
	}

	out := make([]protocol.DSHPersonaCardView, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].Name < out[j].Name
	})
	resp.Cards = out
	return resp
}

// ApplyOrStagePersona writes a persona card directly into live DSH `soul-md` when ready;
// when DSH is not installed or not started yet, stages it in SQLite app_settings for automatic flush on OnDSHReady.
func (s *ChatService) ApplyOrStagePersona(ctx context.Context, name, content string, activate bool) (staged bool, err error) {
	cleanName := strings.TrimSpace(name)
	cleanContent := strings.TrimSpace(content)
	if cleanName == "" || cleanContent == "" {
		return false, &DomainError{Sentinel: ErrInvalidArgument, Message: "DSH 角色卡名称与正文均不能为空"}
	}

	if s.host != nil {
		if client, ok := s.host.Client().(dshPersonaClient); ok && client != nil {
			if st := s.Status(ctx); st.State == "ready" {
				if err := client.UpsertPersona(ctx, cleanName, cleanContent, activate); err != nil {
					s.logger.Warn("upsert persona into ready dsh failed", "name", cleanName, "error", err)
					return false, fmt.Errorf("写入已就绪 DSH 角色卡失败: %w", err)
				}
				return false, nil
			}
		}
	}

	if s.store == nil {
		return false, ErrDSHNotReady
	}
	if err := s.personas.stage(ctx, cleanName, cleanContent, activate); err != nil {
		return false, err
	}
	return true, nil
}

// FlushPendingPersonas writes any staged offline DSH persona cards into live DSH `soul-md` and clears succeeded entries.
func (s *ChatService) FlushPendingPersonas(ctx context.Context) error {
	if s.store == nil || s.host == nil {
		return nil
	}
	client, ok := s.host.Client().(dshPersonaClient)
	if !ok || client == nil {
		return nil
	}
	return s.personas.flush(ctx, client)
}

func (s *ChatService) readPendingPersonas(ctx context.Context) []pendingDSHPersona {
	return s.personas.read(ctx)
}

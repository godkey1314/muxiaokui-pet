package engine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
)

const (
	voiceInterruptSyncStartTag = "<<VOICE_INTERRUPT_SYNC>>"
	voiceInterruptSyncEndTag   = "<</VOICE_INTERRUPT_SYNC>>"
	voiceInterruptQuotePrefix  = "你上一句回复仅实际播报到「"
	voiceInterruptQuoteSuffix  = "」便被用户插话打断"
)

type interruptedTurnSync struct {
	spokenMarked string
	spokenChars  int
	totalChars   int
	playedMS     int64
}

type userWireRole int

const (
	userWireRoleUser userWireRole = iota
	userWireRoleContext
	userWireRoleProactive
)

// turnAttributionState tracks whether the active DSH turn belongs to a real user prompt
// or a proactive plugin wake-up, preventing per-turn context snapshots (runtime-context,
// heartbeat-time, latest-reminder, model-selection) from mislabeling normal replies as proactive.
type turnAttributionState struct {
	inExplicitTurn bool
	hasUser        bool
	proactive      bool
	hasAssistant   bool
	requestID      string
}

func (t *turnAttributionState) reset() {
	*t = turnAttributionState{}
}

func (t *turnAttributionState) onTurnStart() {
	t.inExplicitTurn = true
	t.hasUser = false
	t.proactive = false
	t.hasAssistant = false
	t.requestID = ""
}

func (t *turnAttributionState) onUserMessage(role userWireRole, rpcID string, matchedPending bool) {
	if matchedPending || role == userWireRoleUser {
		t.hasUser = true
		t.proactive = false
		t.hasAssistant = false
		if rpcID != "" {
			t.requestID = rpcID
		}
		return
	}
	if role == userWireRoleContext {
		return
	}
	// Proactive plugin trigger only claims turns that have no real user prompt (or a fresh implicit turn after an assistant reply).
	if !t.hasUser || (t.hasAssistant && !t.inExplicitTurn) {
		t.hasUser = false
		t.proactive = true
		t.hasAssistant = false
		t.requestID = ""
	}
}

func (t *turnAttributionState) isProactiveAssistant() bool {
	return t.proactive && !t.hasUser
}

func (t *turnAttributionState) onAssistantMessage(hasText bool) {
	if hasText {
		t.hasAssistant = true
	}
}

func (t *turnAttributionState) onTurnEnd() {
	t.reset()
}

func classifyUserWireSource(kind, form string, sectionNames []string) userWireRole {
	k := strings.ToLower(strings.TrimSpace(kind))
	f := strings.ToLower(strings.TrimSpace(form))
	if k == "" || k == "user" {
		return userWireRoleUser
	}
	// DSH per-turn context/system notices & non-heartbeat plugin snapshots never initiate a proactive turn.
	if f == "notice" || (f == "snapshot" && k != "heartbeat") || k == "runtime-context" || k == "latest-reminder" || k == "model-selection" || k == "system-reminder" {
		return userWireRoleContext
	}
	if k == "heartbeat" && len(sectionNames) > 0 {
		allTimeSnapshots := true
		for _, name := range sectionNames {
			n := strings.ToLower(strings.TrimSpace(name))
			if n != "heartbeat-time" && !strings.HasSuffix(n, "-time") {
				allTimeSnapshots = false
				break
			}
		}
		if allTimeSnapshots {
			return userWireRoleContext
		}
	}
	return userWireRoleProactive
}

func parseUserWireEvent(ev dsh.SessionWireEvent) (msg protocol.ChatMessage, role userWireRole, ok bool, parsed bool) {
	var data struct {
		ID      string `json:"id"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Source struct {
			Kind     string `json:"kind"`
			Form     string `json:"form"`
			Sections []struct {
				Name string `json:"name"`
			} `json:"sections"`
		} `json:"source"`
	}
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		return protocol.ChatMessage{}, userWireRoleContext, false, false
	}
	sectionNames := make([]string, 0, len(data.Source.Sections))
	for _, sec := range data.Source.Sections {
		if n := strings.TrimSpace(sec.Name); n != "" {
			sectionNames = append(sectionNames, n)
		}
	}
	role = classifyUserWireSource(data.Source.Kind, data.Source.Form, sectionNames)
	var sb strings.Builder
	for _, blk := range data.Content {
		if blk.Type == "text" && blk.Text != "" {
			sb.WriteString(blk.Text)
		}
	}
	text := strings.TrimSpace(sb.String())
	if text == "" {
		return protocol.ChatMessage{}, role, false, true
	}
	id := data.ID
	if id == "" {
		id = fmt.Sprintf("u-%d", ev.Seq)
	}
	return protocol.ChatMessage{
		ID:          id,
		Role:        "user",
		Content:     text,
		Source:      "user",
		TimestampMs: ev.Time,
	}, role, true, true
}

func extractUserRPCID(raw json.RawMessage) string {
	var data struct {
		Source struct {
			RPCID string `json:"rpcId"`
		} `json:"source"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return ""
	}
	return strings.TrimSpace(data.Source.RPCID)
}

func parseAssistantWireEvent(ev dsh.SessionWireEvent, isProactive bool) (protocol.ChatMessage, bool) {
	var data struct {
		Interrupted bool `json:"interrupted"`
		Message     struct {
			ID      string `json:"id"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(ev.Data, &data); err != nil {
		return protocol.ChatMessage{}, false
	}
	var sb strings.Builder
	for _, blk := range data.Message.Content {
		if blk.Type == "text" && blk.Text != "" {
			sb.WriteString(blk.Text)
		}
	}
	text := strings.TrimSpace(sb.String())
	if text == "" && !data.Interrupted {
		return protocol.ChatMessage{}, false
	}
	source := "reply"
	if isProactive {
		source = "proactive"
	}
	id := data.Message.ID
	if id == "" {
		id = fmt.Sprintf("a-%d", ev.Seq)
	}
	return protocol.ChatMessage{
		ID:          id,
		Role:        "assistant",
		Content:     text,
		Source:      source,
		TimestampMs: ev.Time,
		Interrupted: data.Interrupted,
	}, true
}

func extractTurnEndError(raw json.RawMessage) string {
	var data struct {
		Reason json.RawMessage `json:"reason"`
	}
	if json.Unmarshal(raw, &data) != nil || len(data.Reason) == 0 {
		return ""
	}
	var reasonStr string
	if json.Unmarshal(data.Reason, &reasonStr) == nil {
		if reasonStr == "completed" || reasonStr == "aborted" || reasonStr == "cancelled" || reasonStr == "" {
			return ""
		}
		return dsh.SanitizeSensitiveText("本轮回复异常结束：" + reasonStr)
	}
	var reasonObj struct {
		Kind    string `json:"kind"`
		Type    string `json:"type"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(data.Reason, &reasonObj) != nil {
		return ""
	}
	kind := strings.ToLower(strings.TrimSpace(reasonObj.Kind))
	if kind == "" {
		kind = strings.ToLower(strings.TrimSpace(reasonObj.Type))
	}
	if kind == "" || kind == "completed" || kind == "aborted" || kind == "cancelled" || kind == "stop" {
		return ""
	}
	if msg := strings.TrimSpace(reasonObj.Message); msg != "" {
		return dsh.SanitizeSensitiveText(msg)
	}
	if msg := strings.TrimSpace(reasonObj.Error); msg != "" {
		return dsh.SanitizeSensitiveText(msg)
	}
	return dsh.SanitizeSensitiveText("本轮对话请求失败（" + kind + "），请检查模型 API 密钥与额度配置")
}

func extractAssistantOutputTokens(raw json.RawMessage) int {
	var data struct {
		Message struct {
			Usage struct {
				Output           int `json:"output"`
				OutputTokens     int `json:"outputTokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		} `json:"message"`
		Usage struct {
			Output           int `json:"output"`
			OutputTokens     int `json:"outputTokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return 0
	}
	for _, n := range []int{
		data.Message.Usage.Output,
		data.Message.Usage.OutputTokens,
		data.Message.Usage.CompletionTokens,
		data.Usage.Output,
		data.Usage.OutputTokens,
		data.Usage.CompletionTokens,
	} {
		if n > 0 {
			return n
		}
	}
	return 0
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func randomHexID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// FormatUserSpeechWithAffect prepends lightweight, zero-VRAM natural Chinese mood/acoustic cues
// decoded by SenseVoice (e.g. "[用户开心地笑着说]：...") before sending speech text to DSH.
func FormatUserSpeechWithAffect(text, emotion string, events []string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	emoDesc := mapSenseVoiceEmotion(emotion)
	eventDescs := make([]string, 0, len(events))
	seen := make(map[string]struct{}, len(events))
	for _, raw := range events {
		desc := mapSenseVoiceEvent(raw)
		if desc == "" {
			continue
		}
		if _, dup := seen[desc]; dup {
			continue
		}
		seen[desc] = struct{}{}
		eventDescs = append(eventDescs, desc)
	}
	if emoDesc == "" && len(eventDescs) == 0 {
		return trimmed
	}
	var cue strings.Builder
	cue.WriteString("[用户")
	if emoDesc != "" {
		cue.WriteString(emoDesc)
		if len(eventDescs) > 0 {
			cue.WriteString("地")
		}
	}
	if len(eventDescs) > 0 {
		cue.WriteString(strings.Join(eventDescs, "、"))
	} else if emoDesc != "" {
		cue.WriteString("地")
	}
	cue.WriteString("说]：")
	cue.WriteString(trimmed)
	return cue.String()
}

func mapSenseVoiceEmotion(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "HAPPY":
		return "开心"
	case "SAD":
		return "难过"
	case "ANGRY":
		return "生气"
	case "FEARFUL":
		return "紧张不安"
	case "DISGUSTED":
		return "不满"
	case "SURPRISED":
		return "惊讶"
	default:
		return ""
	}
}

func mapSenseVoiceEvent(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "laughter":
		return "笑着"
	case "crying":
		return "带着哭腔"
	case "sigh":
		return "叹了口气"
	case "cough":
		return "咳嗽了一声"
	case "sneeze":
		return "打了个喷嚏"
	case "applause":
		return "鼓着掌"
	default:
		return ""
	}
}

func sanitizeForgedInterruptTags(raw string) string {
	s := strings.ReplaceAll(raw, voiceInterruptSyncStartTag, "")
	s = strings.ReplaceAll(s, voiceInterruptSyncEndTag, "")
	return strings.TrimSpace(s)
}

var reUserAffectPrefix = regexp.MustCompile(`^\[用户[^\]]{1,24}说\]：`)

func stripUserAffectPrefix(raw string) string {
	trimmed := strings.TrimSpace(raw)
	return strings.TrimSpace(reUserAffectPrefix.ReplaceAllString(trimmed, ""))
}

func buildVoiceInterruptSyncBlock(spokenMarked string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(spokenMarked), voiceInterruptSyncEndTag, "")
	return voiceInterruptSyncStartTag + "\n[系统语音同步：" + voiceInterruptQuotePrefix + clean + voiceInterruptQuoteSuffix + "，后半段未说出口的内容用户完全没有听到。请基于这一真实进度继续对话，切勿假设用户听到了未播出的后半段。]\n" + voiceInterruptSyncEndTag
}

func extractVoiceInterruptSync(raw string) (markedSpoken string, cleanUser string, found bool) {
	startIdx := strings.Index(raw, voiceInterruptSyncStartTag)
	if startIdx < 0 {
		return "", raw, false
	}
	endIdx := strings.Index(raw[startIdx:], voiceInterruptSyncEndTag)
	if endIdx < 0 {
		return "", raw, false
	}
	endAbs := startIdx + endIdx + len(voiceInterruptSyncEndTag)
	block := raw[startIdx:endAbs]
	if qStart := strings.Index(block, voiceInterruptQuotePrefix); qStart >= 0 {
		rest := block[qStart+len(voiceInterruptQuotePrefix):]
		if qEnd := strings.Index(rest, voiceInterruptQuoteSuffix); qEnd >= 0 {
			markedSpoken = strings.TrimSpace(rest[:qEnd])
		}
	}
	before := strings.TrimSpace(raw[:startIdx])
	after := strings.TrimSpace(raw[endAbs:])
	switch {
	case before != "" && after != "":
		cleanUser = before + "\n" + after
	case after != "":
		cleanUser = after
	default:
		cleanUser = before
	}
	return markedSpoken, cleanUser, true
}

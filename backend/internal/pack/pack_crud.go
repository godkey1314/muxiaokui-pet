package pack

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// GetActivePackView returns a release-safe public snapshot of the active character pack for Player rendering.
func (l *Loader) GetActivePackView(ctx context.Context) (protocol.ActivePackResponse, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	packID, m, packDir, err := l.loadActiveManifestLocked(ctx)
	if err != nil {
		return protocol.ActivePackResponse{}, err
	}

	resp := protocol.ActivePackResponse{
		ID:          packID,
		Name:        fallbackName(m.Name, packID),
		Version:     fallbackVersion(m.Version),
		Description: strings.TrimSpace(m.Description),
		DouyinURL:   displayDouyinURL(m.DouyinURL),
	}

	if bg, err := l.resolveBackdropFromManifestLocked(m, packDir); err == nil {
		if info, statErr := os.Stat(bg.Path); statErr == nil && !info.IsDir() {
			resp.HasBackdrop = true
			resp.BackdropKind = bg.Kind
			resp.BackdropMime = bg.MimeType
			resp.BackdropVersion = fileVersionTag(info)
		}
	}
	l.applyVoiceRefViewLocked(&resp, m, packDir)
	return resp, nil
}

// ListPacks enumerates all valid character packs under packsDir.
func (l *Loader) ListPacks(ctx context.Context) (protocol.PackListResponse, error) {
	_, ffmpegErr := l.transcoder.ResolveFFmpegBinary()

	l.mu.RLock()
	defer l.mu.RUnlock()

	activeID := l.activePackIDLocked(ctx)

	entries, err := os.ReadDir(l.packsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return protocol.PackListResponse{}, fmt.Errorf("read packs directory: %w", err)
	}

	type loadedEntry struct {
		id      string
		m       Manifest
		packDir string
	}
	loaded := make([]loadedEntry, 0, len(entries))
	hasActive := false
	for _, ent := range entries {
		name := ent.Name()
		if !ent.IsDir() || strings.HasPrefix(name, ".") || !isValidPackID(name) {
			continue
		}
		m, packDir, loadErr := l.loadManifestLocked(name)
		if loadErr != nil {
			continue
		}
		loaded = append(loaded, loadedEntry{id: name, m: m, packDir: packDir})
		if activeID != "" && strings.EqualFold(name, activeID) {
			hasActive = true
		}
	}
	if !hasActive {
		activeID = ""
	}

	items := make([]protocol.CharacterPackView, 0, len(loaded))
	for _, entry := range loaded {
		items = append(items, l.buildPackViewLocked(entry.id, entry.m, entry.packDir, activeID))
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].ID < items[j].ID
	})

	return protocol.PackListResponse{
		PacksDir:     l.packsDir,
		ActivePackID: activeID,
		FFmpegReady:  ffmpegErr == nil,
		Items:        items,
	}, nil
}

// CreatePack creates a new private character pack (strictly under packs/local-*) via an atomic staging directory.
func (l *Loader) CreatePack(ctx context.Context, req protocol.CreatePackRequest) (protocol.CharacterPackView, error) {
	id := strings.TrimSpace(req.ID)
	if !isValidPrivatePackID(id) {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 私有角色包 ID 必须以 %q 开头，仅含字母/数字/短横线/下划线且不超过 64 字符", ErrInvalidPackID, PrivatePackPrefix)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = id
	}
	if err := validateManifestTextFields(name, req.Description, req.SystemPrompt, req.RefText); err != nil {
		return protocol.CharacterPackView{}, err
	}

	if err := os.MkdirAll(l.packsDir, 0o755); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("create packs dir: %w", err)
	}

	stageDir, err := l.createStagingDir("create-")
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	packStageDir := filepath.Join(stageDir, "pack")
	if err := os.MkdirAll(packStageDir, 0o755); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("create staging pack dir: %w", err)
	}

	manifest := Manifest{
		ID:           id,
		Name:         name,
		Version:      "0.1.0",
		Description:  strings.TrimSpace(req.Description),
		SystemPrompt: strings.TrimSpace(req.SystemPrompt),
		Media:        MediaSpec{},
		Voice: VoiceSpec{
			RefText: strings.TrimSpace(req.RefText),
		},
	}

	if err := writeManifestAtomic(packStageDir, manifest); err != nil {
		return protocol.CharacterPackView{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	targetDir, err := safeJoin(l.packsDir, id)
	if err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %w", ErrInvalidPackID, err)
	}
	if _, statErr := os.Lstat(targetDir); statErr == nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrPackAlreadyExists, id)
	}
	if err := fsutil.RenameWithRetry(packStageDir, targetDir); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("commit new pack directory: %w", err)
	}
	activeID := l.activePackIDLocked(ctx)
	if activeID == "" {
		if writer, ok := l.settings.(SettingWriter); ok && writer != nil {
			if setErr := writer.SetSetting(ctx, settingActivePackID, id); setErr == nil {
				activeID = id
			}
		}
	}
	return l.buildPackViewLocked(id, manifest, targetDir, activeID), nil
}

// UpdatePack updates metadata fields of a private character pack (non-local packs are read-only).
func (l *Loader) UpdatePack(ctx context.Context, packID string, req protocol.UpdatePackRequest) (protocol.CharacterPackView, error) {
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.CharacterPackView{}, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 角色包名称不能为空", ErrInvalidMedia)
	}
	if err := validateManifestTextFields(name, req.Description, req.SystemPrompt, req.RefText); err != nil {
		return protocol.CharacterPackView{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.CharacterPackView{}, err
	}
	m.ID = id
	m.Name = name
	m.Description = strings.TrimSpace(req.Description)
	m.SystemPrompt = strings.TrimSpace(req.SystemPrompt)
	m.Voice.RefText = strings.TrimSpace(req.RefText)
	douyinURL, err := normalizeDouyinURL(req.DouyinURL)
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	m.DouyinURL = douyinURL

	if err := writeManifestAtomic(packDir, m); err != nil {
		return protocol.CharacterPackView{}, err
	}
	return l.buildPackViewLocked(id, m, packDir, l.activePackIDLocked(ctx)), nil
}

// SetActivePack validates and persists active_pack_id so Player and TTS switch immediately.
func (l *Loader) SetActivePack(ctx context.Context, packID string) (protocol.CharacterPackView, error) {
	id := strings.TrimSpace(packID)
	if err := l.ValidatePackID(id); err != nil {
		return protocol.CharacterPackView{}, err
	}
	writer, ok := l.settings.(SettingWriter)
	if !ok || writer == nil {
		return protocol.CharacterPackView{}, ErrSettingsReadOnly
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.CharacterPackView{}, err
	}
	if err := writer.SetSetting(ctx, settingActivePackID, id); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("persist active pack %s: %w", id, err)
	}
	return l.buildPackViewLocked(id, m, packDir, id), nil
}

// DeletePack atomically moves a private character pack out of packsDir before updating active_pack_id
// and removing files outside the write lock, preventing half-deleted directories when Windows holds open handles.
func (l *Loader) DeletePack(ctx context.Context, packID string) (protocol.PackDeleteResponse, error) {
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.PackDeleteResponse{}, err
	}

	var trashPath string
	var nextActive string

	l.mu.Lock()
	packDir, err := safeJoin(l.packsDir, id)
	if err != nil {
		l.mu.Unlock()
		return protocol.PackDeleteResponse{}, fmt.Errorf("%w: 角色包路径无效", ErrInvalidPackID)
	}
	lstat, err := os.Lstat(packDir)
	if err != nil {
		l.mu.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			return protocol.PackDeleteResponse{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.PackDeleteResponse{}, fmt.Errorf("stat pack dir: %w", err)
	}
	if lstat.Mode()&os.ModeSymlink != 0 || !lstat.IsDir() {
		l.mu.Unlock()
		return protocol.PackDeleteResponse{}, fmt.Errorf("%w: 非法角色包目录", ErrInvalidPackID)
	}
	realPacks, err := filepath.EvalSymlinks(l.packsDir)
	if err != nil {
		l.mu.Unlock()
		return protocol.PackDeleteResponse{}, fmt.Errorf("resolve packs root: %w", err)
	}
	realPackDir, err := filepath.EvalSymlinks(packDir)
	if err != nil || !isSubpath(realPacks, realPackDir) {
		l.mu.Unlock()
		return protocol.PackDeleteResponse{}, fmt.Errorf("%w: 角色包路径越界", ErrInvalidPackID)
	}

	// Capture active setting before moving the directory out of packsDir so existence checks still see it.
	nextActive = l.activePackIDLocked(ctx)
	// Atomically move out of active packs directory first: if Windows holds an open file handle,
	// os.Rename fails cleanly without leaving a half-deleted directory or mutating SQLite.
	trashPath = filepath.Join(realPacks, ".staging-delete-"+randomHex(8))
	if renameErr := fsutil.RenameWithRetry(realPackDir, trashPath); renameErr != nil {
		l.mu.Unlock()
		return protocol.PackDeleteResponse{}, fmt.Errorf("%w: 角色包文件正在被播放或语音服务占用，请稍后重试", ErrPackBusy)
	}

	if strings.EqualFold(nextActive, id) {
		replacement := l.nextAvailablePackIDLocked(id)
		if writer, ok := l.settings.(SettingWriter); ok && writer != nil {
			if setErr := writer.SetSetting(ctx, settingActivePackID, replacement); setErr != nil {
				// Restore directory if SQLite persistence fails; never delete trashPath on rollback failure.
				if rbErr := fsutil.RenameWithRetry(trashPath, realPackDir); rbErr != nil {
					if _, movedOut := fsutil.PreserveBackupDir(realPacks, trashPath, "delete-"+id, true); !movedOut {
						fsutil.PreserveStageDir(trashPath, true)
					}
					l.mu.Unlock()
					return protocol.PackDeleteResponse{}, fmt.Errorf("reset active pack (%w) and rollback failed (%v); backup preserved", setErr, rbErr)
				}
				l.mu.Unlock()
				return protocol.PackDeleteResponse{}, fmt.Errorf("reset active pack: %w", setErr)
			}
		}
		nextActive = replacement
	}
	l.mu.Unlock()

	// Remove the moved trash directory outside Loader.mu so read traffic is never blocked.
	_ = os.RemoveAll(trashPath)

	return protocol.PackDeleteResponse{
		Status:       "deleted",
		ID:           id,
		ActivePackID: nextActive,
	}, nil
}

func (l *Loader) buildPackViewLocked(id string, m Manifest, packDir, activeID string) protocol.CharacterPackView {
	view := protocol.CharacterPackView{
		ID:           id,
		Name:         fallbackName(m.Name, id),
		Version:      fallbackVersion(m.Version),
		Description:  strings.TrimSpace(m.Description),
		SystemPrompt: strings.TrimSpace(m.SystemPrompt),
		RefText:      strings.TrimSpace(m.Voice.RefText),
		DouyinURL:    displayDouyinURL(m.DouyinURL),
		Active:       strings.EqualFold(id, activeID),
	}

	if bg, err := l.resolveBackdropFromManifestLocked(m, packDir); err == nil {
		slotView := buildSlotView(id, "backdrop", bg, m.Media.Meta["backdrop"])
		if bg.Kind == "image" && (slotView.Width == 0 || slotView.Height == 0) {
			if w, h, imgErr := readImageDimensions(bg.Path, filepath.Ext(bg.Path)); imgErr == nil {
				slotView.Width = w
				slotView.Height = h
			}
		}
		view.Backdrop = slotView
	}
	if audio, err := l.resolveRefAudioFromManifestLocked(m, packDir); err == nil {
		slotView := buildSlotView(id, "refAudio", audio, m.Media.Meta["refAudio"])
		if wavInfo, wavErr := inspectWAVHeaderOnly(audio.Path); wavErr == nil {
			slotView.SampleRate = wavInfo.SampleRate
			slotView.Channels = wavInfo.Channels
			slotView.DurationSec = wavInfo.DurationSec
		}
		view.RefAudio = slotView
	}
	return view
}

func buildSlotView(packID, slot string, resolved ResolvedMedia, meta MediaMeta) protocol.PackMediaSlotView {
	info, err := os.Stat(resolved.Path)
	if err != nil || info.IsDir() {
		return protocol.PackMediaSlotView{}
	}
	vTag := fileVersionTag(info)
	previewURL := fmt.Sprintf("/api/studio/packs/%s/media/%s?v=%s", url.PathEscape(packID), url.PathEscape(slot), url.QueryEscape(vTag))
	return protocol.PackMediaSlotView{
		Exists:      true,
		Filename:    filepath.Base(resolved.Path),
		MimeType:    resolved.MimeType,
		Kind:        resolved.Kind,
		SizeBytes:   info.Size(),
		DurationSec: round2(meta.DurationSec),
		Width:       meta.Width,
		Height:      meta.Height,
		VersionTag:  vTag,
		URL:         previewURL,
	}
}

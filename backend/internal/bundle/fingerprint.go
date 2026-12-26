package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

// diffAssetEntries lists source entries that are new or changed relative to local (matched by ID,
// case-insensitive). Unchanged entries are omitted; local-only entries are ignored (deletions ignored).
func diffAssetEntries(src, local []petassets.AssetEntrySnapshot) []protocol.BundlePreviewEntry {
	localHash := make(map[string]string, len(local))
	for _, e := range local {
		localHash[strings.ToLower(e.ID)] = e.Hash
	}
	var out []protocol.BundlePreviewEntry
	for _, e := range src {
		prev, exists := localHash[strings.ToLower(e.ID)]
		switch {
		case !exists:
			out = append(out, protocol.BundlePreviewEntry{ID: e.ID, Label: e.Label, Status: protocol.BundlePreviewStatusNew})
		case prev != e.Hash:
			out = append(out, protocol.BundlePreviewEntry{ID: e.ID, Label: e.Label, Status: protocol.BundlePreviewStatusChanged})
		}
	}
	return out
}

// voiceLineContentHash hashes a voice line's content (spoken text, bubble text, speaker slot and
// audio bytes hash), excluding machine-local VersionTag / UpdatedAt / audio filename fields.
func voiceLineContentHash(ln pack.VoicePackLineSnapshot) string {
	payload := struct {
		Text        string `json:"text"`
		BubbleText  string `json:"bubbleText"`
		SpeakerSlot string `json:"speakerSlot"`
		AudioSHA    string `json:"audioSha"`
	}{ln.Text, ln.BubbleText, ln.SpeakerSlot, ln.AudioSHA}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

func canonicalGroupIDs(ids []string) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if t := strings.ToLower(strings.TrimSpace(id)); t != "" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// diffVoicePackSnapshots lists source groups / slots / lines that are new or changed relative to local.
func diffVoicePackSnapshots(src, local pack.VoicePackSnapshot) (groups []protocol.BundlePreviewEntry, slots []protocol.BundlePreviewVoiceSlot, lines []protocol.BundlePreviewVoiceLine) {
	localGroups := map[string]string{}
	for _, g := range local.Groups {
		localGroups[strings.ToLower(g.ID)] = g.Label
	}
	for _, g := range src.Groups {
		prev, exists := localGroups[strings.ToLower(g.ID)]
		switch {
		case !exists:
			groups = append(groups, protocol.BundlePreviewEntry{ID: g.ID, Label: g.Label, Status: protocol.BundlePreviewStatusNew})
		case prev != g.Label:
			groups = append(groups, protocol.BundlePreviewEntry{ID: g.ID, Label: g.Label, Status: protocol.BundlePreviewStatusChanged})
		}
	}

	type slotMeta struct {
		label  string
		groups string
	}
	localSlots := map[string]slotMeta{}
	for _, sl := range local.Slots {
		localSlots[strings.ToLower(sl.Slot)] = slotMeta{label: sl.Label, groups: canonicalGroupIDs(sl.GroupIDs)}
	}
	for _, sl := range src.Slots {
		prev, exists := localSlots[strings.ToLower(sl.Slot)]
		cur := slotMeta{label: sl.Label, groups: canonicalGroupIDs(sl.GroupIDs)}
		switch {
		case !exists:
			slots = append(slots, protocol.BundlePreviewVoiceSlot{Slot: sl.Slot, Label: sl.Label, Status: protocol.BundlePreviewStatusNew})
		case prev != cur:
			slots = append(slots, protocol.BundlePreviewVoiceSlot{Slot: sl.Slot, Label: sl.Label, Status: protocol.BundlePreviewStatusChanged})
		}
	}

	type lineMeta struct {
		slot string
		hash string
	}
	localLines := map[string]lineMeta{}
	for _, ln := range local.Lines {
		localLines[strings.ToLower(ln.LineID)] = lineMeta{slot: strings.ToLower(ln.Slot), hash: voiceLineContentHash(ln)}
	}
	for _, ln := range src.Lines {
		prev, exists := localLines[strings.ToLower(ln.LineID)]
		curHash := voiceLineContentHash(ln)
		switch {
		case !exists:
			lines = append(lines, protocol.BundlePreviewVoiceLine{SlotID: ln.Slot, LineID: ln.LineID, Text: ln.Text, Status: protocol.BundlePreviewStatusNew})
		case prev.slot != strings.ToLower(ln.Slot) || prev.hash != curHash:
			lines = append(lines, protocol.BundlePreviewVoiceLine{SlotID: ln.Slot, LineID: ln.LineID, Text: ln.Text, Status: protocol.BundlePreviewStatusChanged})
		}
	}
	return groups, slots, lines
}

// diffBindingPreviews lists source bindings that are new or changed relative to local, annotated with
// missing rule / performance / voice-slot references under refs.
func diffBindingPreviews(src, local characterBindingsPayload, refs bindingRefSets) []protocol.BundlePreviewBinding {
	gameIDs := make([]string, 0, len(src))
	for gid := range src {
		gameIDs = append(gameIDs, gid)
	}
	sort.Strings(gameIDs)
	var out []protocol.BundlePreviewBinding
	for _, gid := range gameIDs {
		localByEvent := map[string]protocol.MinigameEventBinding{}
		if le, ok := local[gid]; ok {
			for _, lb := range le.Bindings {
				localByEvent[strings.TrimSpace(lb.EventKey)] = lb
			}
		}
		for _, b := range src[gid].Bindings {
			evKey := strings.TrimSpace(b.EventKey)
			prev, exists := localByEvent[evKey]
			status := ""
			switch {
			case !exists:
				status = protocol.BundlePreviewStatusNew
			case !bindingsEqual(prev, b):
				status = protocol.BundlePreviewStatusChanged
			default:
				continue
			}
			mode := strings.TrimSpace(b.Mode)
			if mode == "" {
				mode = "custom"
			}
			out = append(out, protocol.BundlePreviewBinding{
				GameID:      gid,
				EventKey:    evKey,
				Mode:        mode,
				Status:      status,
				MissingRefs: bindingMissingRefs(b, refs),
			})
		}
	}
	return out
}

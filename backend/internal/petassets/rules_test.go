package petassets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func floatPtr(v float64) *float64 {
	return &v
}

func sampleValidStateVars() []protocol.PetStateVarSpec {
	return []protocol.PetStateVarSpec{
		{
			Key:          "feed_count",
			Label:        "饱腹次数",
			Type:         "number",
			DefaultValue: 0,
			Min:          floatPtr(0),
			Max:          floatPtr(3),
			DecayAfterMS: 60000,
			Hud: &protocol.PetStateVarHud{
				Category:       "food",
				Icon:           "🍙",
				FullFlagKey:    "is_full_fat",
				FullPromptText: "吃撑啦！",
			},
		},
		{
			Key:          "is_full_fat",
			Label:        "吃撑状态",
			Type:         "boolean",
			DefaultValue: false,
		},
	}
}

func sampleValidRule(id string, triggers ...protocol.PetRuleTrigger) protocol.PetInteractionRule {
	if len(triggers) == 0 {
		triggers = []protocol.PetRuleTrigger{{Type: "poke"}}
	}
	return protocol.PetInteractionRule{
		ID:            id,
		Name:          "测试规则-" + id,
		Enabled:       true,
		CooldownMS:    3000,
		Weight:        10,
		Triggers:      triggers,
		ConditionMode: "all",
		Conditions: []protocol.PetRuleCondition{
			{VarKey: "feed_count", Op: "gte", Value: 0},
		},
		Steps: []protocol.PetRuleStep{
			{
				Kind:          "perform",
				DurationMS:    1800,
				PerformanceID: "perf_happy_wave",
				EquipItemIDs:  []string{"hat_christmas"},
				VoiceSlot:     "greet",
				BubbleText:    "你好呀！",
				QuickAction: &protocol.PetQuickAction{
					Type:     "open_inventory",
					Category: "food",
					Label:    "喂一口",
				},
			},
		},
		AfterEffects: []protocol.PetRuleEffect{
			{Type: "inc_var", VarKey: "feed_count", Delta: floatPtr(1)},
		},
	}
}

func TestRulesColdStartEmptyAndDefaultSeedFallback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := NewManager(root)

	// 1. Neither store nor default-rules.json -> empty non-nil JSON array.
	emptyResp, err := mgr.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules cold start failed: %v", err)
	}
	if emptyResp.Rules == nil || len(emptyResp.Rules) != 0 || emptyResp.VersionTag == "" {
		t.Fatalf("expected non-nil empty rules with versionTag, got %+v", emptyResp)
	}
	rawEmpty, _ := json.Marshal(emptyResp)
	if !bytes.Contains(rawEmpty, []byte(`"rules":[]`)) {
		t.Fatalf("expected JSON rules:[], got %s", string(rawEmpty))
	}

	// Without settings store, SaveRules must fail with ErrRulesStoreUnavailable.
	if _, err := mgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{}}); !errors.Is(err, ErrRulesStoreUnavailable) {
		t.Fatalf("expected ErrRulesStoreUnavailable without store, got %v", err)
	}

	// 2. Wrapped default-rules.json object loads cleanly on cold start (stateVars + rules).
	seedRule := sampleValidRule("seed_meal_reminder", protocol.PetRuleTrigger{
		Type:  "schedule_time",
		Times: []string{"08:00", "12:00", "18:30"},
	})
	wrappedSeed, _ := json.Marshal(map[string]any{
		"stateVars": sampleValidStateVars(),
		"rules":     []protocol.PetInteractionRule{seedRule},
	})
	seedPath := filepath.Join(root, defaultRulesFileName)
	if err := os.WriteFile(seedPath, wrappedSeed, 0o644); err != nil {
		t.Fatalf("write default-rules.json: %v", err)
	}

	seededResp, err := mgr.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules with default-rules.json failed: %v", err)
	}
	if len(seededResp.Rules) != 1 || seededResp.Rules[0].ID != "seed_meal_reminder" || len(seededResp.StateVars) != 2 {
		t.Fatalf("expected 1 seed rule & 2 stateVars loaded, got %+v", seededResp)
	}
	if seededResp.VersionTag == emptyResp.VersionTag {
		t.Fatalf("expected versionTag to reflect non-empty rule content")
	}

	// 3. Extra unknown legacy keys in default-rules.json are safely ignored by json.Unmarshal.
	unknownFieldsSeed := `{"stateVars":[{"key":"feed_count","label":"饱腹次数","type":"number","defaultValue":0,"hud":{"category":"food","icon":"🍙","legacyButton":"ignored","fullPromptText":"满啦"}}],"rules":[{"id":"legacy_extra_keys","name":"含多余未知字段","enabled":true,"legacyRank":2,"cooldownMs":500,"weight":10,"triggers":[{"type":"manual_play","legacyFlag":true,"panelLabel":"打招呼","panelIcon":"👋"}],"steps":[{"durationMs":1000,"bubbleText":"你好"}]}]}`
	if err := os.WriteFile(seedPath, []byte(unknownFieldsSeed), 0o644); err != nil {
		t.Fatalf("write seed with unknown keys: %v", err)
	}
	legacyResp, err := mgr.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules with unknown keys failed: %v", err)
	}
	if len(legacyResp.Rules) != 1 || legacyResp.Rules[0].ID != "legacy_extra_keys" || len(legacyResp.StateVars) != 1 {
		t.Fatalf("expected seed with unknown legacy keys to load cleanly, got %+v", legacyResp)
	}

	// 4. Corrupted or invalid default-rules.json degrades gracefully to [] without error.
	for _, badSeed := range []string{
		`{not-valid-json`,
		`{"rules":[{"id":"BAD ID!","name":"invalid","enabled":true,"cooldownMs":0,"weight":1,"triggers":[{"type":"poke"}],"steps":[{"durationMs":1000}]}]}`,
	} {
		if err := os.WriteFile(seedPath, []byte(badSeed), 0o644); err != nil {
			t.Fatalf("write bad default-rules.json: %v", err)
		}
		resp, listErr := mgr.ListRules(ctx)
		if listErr != nil {
			t.Fatalf("corrupted default-rules.json must not fail ListRules, got %v", listErr)
		}
		if resp.Rules == nil || len(resp.Rules) != 0 {
			t.Fatalf("expected empty fallback for invalid default-rules.json, got %+v", resp)
		}
	}
}

func TestRulesSQLitePersistenceAllTenTriggersAndReset(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Place a valid default-rules.json on disk to confirm SQLite overrides it & ResetRules restores it.
	seedPayload, _ := json.Marshal(ruleBundlePayload{
		StateVars: sampleValidStateVars(),
		Rules: []protocol.PetInteractionRule{
			sampleValidRule("disk_seed", protocol.PetRuleTrigger{Type: "item_drop", ItemCategory: "food", Zone: "mouth"}),
		},
	})
	if err := os.WriteFile(filepath.Join(root, defaultRulesFileName), seedPayload, 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	mgr := NewManager(root)
	mgr.SetSettingsStore(st)

	// Cold start before any SQLite save reads disk seed.
	initial, err := mgr.ListRules(ctx)
	if err != nil || len(initial.Rules) != 1 || initial.Rules[0].ID != "disk_seed" || len(initial.StateVars) != 2 {
		t.Fatalf("expected disk seed before SQLite save, got resp=%+v err=%v", initial, err)
	}

	// Build one rule for every supported trigger type (all 10), including minimal manual_play without optional fields.
	allTriggers := []protocol.PetInteractionRule{
		sampleValidRule("r_item_drop", protocol.PetRuleTrigger{Type: "item_drop", ItemCategory: "headwear", Zone: "head"}),
		sampleValidRule("r_item_tease", protocol.PetRuleTrigger{Type: "item_tease", ItemCategory: "food", Zone: "mouth"}),
		sampleValidRule("r_poke", protocol.PetRuleTrigger{Type: "poke"}),
		sampleValidRule("r_orbit", protocol.PetRuleTrigger{Type: "cursor_orbit", MinTurns: 3.0, WindowMS: 4000}),
		sampleValidRule("r_hover", protocol.PetRuleTrigger{Type: "hover_duration", MinMS: 1500}),
		sampleValidRule("r_idle", protocol.PetRuleTrigger{Type: "idle_interval", IntervalMS: 18000}),
		sampleValidRule("r_sched", protocol.PetRuleTrigger{Type: "schedule_time", Times: []string{"08:00", "12:00", "12:00", "18:30"}}),
		sampleValidRule("r_holiday_greg", protocol.PetRuleTrigger{Type: "holiday_date", Calendar: "gregorian", Month: 12, Day: 25}),
		sampleValidRule("r_holiday_lunar", protocol.PetRuleTrigger{Type: "holiday_date", Calendar: "lunar", Month: 1, Day: 1}),
		sampleValidRule("r_manual", protocol.PetRuleTrigger{Type: "manual_play", PanelLabel: "跳支舞", PanelIcon: "💃"}),
		sampleValidRule("r_manual_minimal", protocol.PetRuleTrigger{Type: "manual_play"}),
		sampleValidRule("r_ai_state", protocol.PetRuleTrigger{Type: "ai_chat_state", AIState: "thinking"}),
	}
	allTriggers[0].AfterEffects = []protocol.PetRuleEffect{{Type: "equip_dropped_item", Slot: "head", Mode: "manual"}}
	allTriggers[0].Steps = nil
	allTriggers[0].AfterSteps = []protocol.PetRuleStep{{DurationMS: 1600, BubbleText: "戴上啦！"}}
	allTriggers[7].AfterEffects = []protocol.PetRuleEffect{{Type: "equip_item", Slot: "head", ItemID: "hat_christmas", Mode: "day"}}
	allTriggers[7].ConditionMode = "any"
	allTriggers[3].Steps = append(allTriggers[3].Steps, protocol.PetRuleStep{
		DurationMS:    2500,
		PerformanceID: "perf_dizzy",
		BubbleText:    "天旋地转啦...",
		QuickAction: &protocol.PetQuickAction{
			Type:   "trigger_rule",
			RuleID: "r_manual",
			Label:  "去跳舞",
		},
	})
	// Multi-trigger OR rule: manual_play + idle_interval on one rule.
	allTriggers[9].Triggers = append(allTriggers[9].Triggers, protocol.PetRuleTrigger{Type: "idle_interval", IntervalMS: 60000})

	saved, err := mgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: sampleValidStateVars(),
		Rules:     allTriggers,
	})
	if err != nil {
		t.Fatalf("SaveRules all 10 triggers failed: %v", err)
	}
	if len(saved.Rules) != len(allTriggers) || len(saved.StateVars) != 2 {
		t.Fatalf("expected %d saved rules and 2 stateVars, got %d / %d", len(allTriggers), len(saved.Rules), len(saved.StateVars))
	}
	// Duplicate schedule times must be deduplicated cleanly.
	if len(saved.Rules[6].Triggers[0].Times) != 3 {
		t.Fatalf("expected deduplicated schedule times [08:00 12:00 18:30], got %+v", saved.Rules[6].Triggers[0].Times)
	}
	// Empty steps + non-empty afterSteps and multi-trigger OR + conditionMode=any round-trip cleanly.
	if len(saved.Rules[0].Steps) != 0 || len(saved.Rules[0].AfterSteps) != 1 || saved.Rules[0].AfterSteps[0].Kind != "perform" {
		t.Fatalf("expected steps-empty afterSteps-only rule preserved, got %+v", saved.Rules[0])
	}
	if saved.Rules[7].ConditionMode != "any" || len(saved.Rules[9].Triggers) != 2 {
		t.Fatalf("expected conditionMode=any and 2 OR triggers preserved, got r7=%+v r9=%+v", saved.Rules[7], saved.Rules[9])
	}
	if saved.Rules[10].Triggers[0].Type != "manual_play" || saved.Rules[10].Triggers[0].PanelLabel != "" || saved.Rules[10].Triggers[0].PanelIcon != "" {
		t.Fatalf("expected minimal manual_play trigger preserved without optional fields, got %+v", saved.Rules[10].Triggers[0])
	}
	if saved.Rules[3].Steps[1].QuickAction == nil || saved.Rules[3].Steps[1].QuickAction.Type != "trigger_rule" || saved.Rules[3].Steps[1].QuickAction.RuleID != "r_manual" {
		t.Fatalf("expected trigger_rule quickAction with ruleId preserved, got %+v", saved.Rules[3].Steps[1].QuickAction)
	}

	// Re-open with a fresh Manager against the same SQLite store to verify real persistence.
	restarted := NewManager(root)
	restarted.SetSettingsStore(st)
	loaded, err := restarted.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules after restart failed: %v", err)
	}
	if loaded.VersionTag != saved.VersionTag || len(loaded.Rules) != len(allTriggers) {
		t.Fatalf("reloaded rules mismatch: saved=%s(%d) loaded=%s(%d)", saved.VersionTag, len(saved.Rules), loaded.VersionTag, len(loaded.Rules))
	}

	// Explicit empty save must persist [] and NOT resurrect default-rules.json.
	cleared, err := restarted.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{},
		Rules:     []protocol.PetInteractionRule{},
	})
	if err != nil {
		t.Fatalf("SaveRules empty failed: %v", err)
	}
	if cleared.Rules == nil || len(cleared.Rules) != 0 {
		t.Fatalf("expected empty rules after clearing, got %+v", cleared)
	}
	afterClear, err := restarted.ListRules(ctx)
	if err != nil || len(afterClear.Rules) != 0 {
		t.Fatalf("explicit empty SQLite save must not fall back to default-rules.json, got %+v err=%v", afterClear, err)
	}

	// ResetRules restores default-rules.json cleanly into SQLite.
	resetResp, err := restarted.ResetRules(ctx)
	if err != nil {
		t.Fatalf("ResetRules failed: %v", err)
	}
	if len(resetResp.Rules) != 1 || resetResp.Rules[0].ID != "disk_seed" || len(resetResp.StateVars) != 2 {
		t.Fatalf("expected ResetRules to restore disk_seed, got %+v", resetResp)
	}

	// Concurrent reads and writes remain race-free under -race.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := sampleValidRule("concurrent_rule", protocol.PetRuleTrigger{Type: "poke"})
			r.Weight = idx + 1
			_, _ = restarted.SaveRules(ctx, protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}})
			_, _ = restarted.ListRules(ctx)
		}(i)
	}
	wg.Wait()
}

func TestRulesValidationRejectsInvalidPayloads(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mgr := NewManager(root)
	mgr.SetSettingsStore(st)

	validStep := protocol.PetRuleStep{Kind: "perform", DurationMS: 1200, BubbleText: "ok"}
	baseRule := func() protocol.PetInteractionRule {
		return protocol.PetInteractionRule{
			ID:         "valid_rule",
			Name:       "合法规则",
			Enabled:    true,
			CooldownMS: 1000,
			Weight:     10,
			Triggers:   []protocol.PetRuleTrigger{{Type: "poke"}},
			Steps:      []protocol.PetRuleStep{validStep},
		}
	}

	cases := []struct {
		name  string
		build func() protocol.UpdatePetRulesRequest
	}{
		{
			name: "duplicate stateVar keys",
			build: func() protocol.UpdatePetRulesRequest {
				return protocol.UpdatePetRulesRequest{
					StateVars: []protocol.PetStateVarSpec{
						{Key: "dup_var", Label: "A", Type: "number", DefaultValue: 0},
						{Key: "dup_var", Label: "B", Type: "number", DefaultValue: 1},
					},
				}
			},
		},
		{
			name: "stateVar number default wrong type",
			build: func() protocol.UpdatePetRulesRequest {
				return protocol.UpdatePetRulesRequest{
					StateVars: []protocol.PetStateVarSpec{
						{Key: "bad_num", Label: "坏数字", Type: "number", DefaultValue: "not-a-num"},
					},
				}
			},
		},
		{
			name: "stateVar default outside min/max",
			build: func() protocol.UpdatePetRulesRequest {
				return protocol.UpdatePetRulesRequest{
					StateVars: []protocol.PetStateVarSpec{
						{Key: "out_range", Label: "越界", Type: "number", DefaultValue: 10, Min: floatPtr(0), Max: floatPtr(3)},
					},
				}
			},
		},
		{
			name: "duplicate rule ids",
			build: func() protocol.UpdatePetRulesRequest {
				r1 := baseRule()
				r2 := baseRule()
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r1, r2}}
			},
		},
		{
			name: "invalid uppercase slug id",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.ID = "BadRuleID"
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "manual_play panelLabel exceeds 24 runes rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "manual_play", PanelLabel: "一二三四五六七八九十一二三四五六七八九十一二三四五"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "manual_play panelIcon exceeds 8 runes rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "manual_play", PanelIcon: "123456789"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "empty triggers rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = nil
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "more than 8 triggers rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = make([]protocol.PetRuleTrigger, MaxPetRuleTriggers+1)
				for i := range r.Triggers {
					r.Triggers[i] = protocol.PetRuleTrigger{Type: "poke"}
				}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "legacy poke_count trigger rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "poke_count"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "poke trigger with non-zero windowMs rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "poke", WindowMS: 1000}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "invalid conditionMode rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.ConditionMode = "xor"
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "retired dsh_mood trigger rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "dsh_mood"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "retired cursor_orbit_dizzy trigger rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "cursor_orbit_dizzy", MinTurns: 3}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "retired toy_session_complete trigger rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "toy_session_complete"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "invalid ai_chat_state value",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "ai_chat_state", AIState: "happy"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "item_drop invalid category slug",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "item_drop", ItemCategory: "BAD CAT!"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "item_drop reserved all category",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "item_drop", ItemCategory: "all"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "steps + afterSteps zero rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = nil
				r.AfterSteps = nil
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "steps + afterSteps exceeds 16 rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = make([]protocol.PetRuleStep, 10)
				r.AfterSteps = make([]protocol.PetRuleStep, 7)
				for i := range r.Steps {
					r.Steps[i] = validStep
				}
				for i := range r.AfterSteps {
					r.AfterSteps[i] = validStep
				}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "perform step with interactive config rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind:       "perform",
					DurationMS: 1000,
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 5}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "afterSteps interactive step rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.AfterSteps = []protocol.PetRuleStep{
					{
						Kind: "interactive",
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode: "timed_performance",
							ExitConditions: []protocol.PetInteractiveExitCondition{
								{Metric: "elapsed_sec", Op: "gte", Value: 10},
							},
						},
					},
				}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step missing interactive config rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{Kind: "interactive"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step invalid mode rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "fly_moon",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 10}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step invalid exitMode rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitMode:       "none",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 10}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step empty exitConditions rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind:        "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{Mode: "timed_performance"},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step more than 4 exitConditions rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode: "tap_accelerate",
						ExitConditions: []protocol.PetInteractiveExitCondition{
							{Metric: "elapsed_sec", Op: "gte", Value: 10},
							{Metric: "tap_count", Op: "gte", Value: 5},
							{Metric: "energy", Op: "gte", Value: 10},
							{Metric: "elapsed_sec", Op: "gte", Value: 20},
							{Metric: "tap_count", Op: "gte", Value: 15},
						},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive exitCondition non-gte op rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "lte", Value: 10}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "tap_accelerate rejects catch_count metric",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 3}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "timed_performance rejects energy metric",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "gte", Value: 10}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase rejects tap_count metric",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "tap_count", Op: "gte", Value: 5}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase catch_count out of range (>30) rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 31}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "tap_count fractional value 2.5 rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "tap_count", Op: "gte", Value: 2.5}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "catch_count fractional value 1.5 rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 1.5}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "tap_accelerate explicit zero baseFps rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						BaseFPS:        floatPtr(0),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "gte", Value: 15}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "tap_accelerate explicit zero maxFps rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						MaxFPS:         floatPtr(0),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "gte", Value: 15}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "tap_accelerate explicit zero tapBoost rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						TapBoost:       floatPtr(0),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "gte", Value: 15}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "tap_accelerate negative decayPerSec rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "tap_accelerate",
						DecayPerSec:    floatPtr(-0.5),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "gte", Value: 15}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase explicit zero chaseSpeedPx rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						ChaseSpeedPx:   floatPtr(0),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 3}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase explicit zero catchRadiusPx rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						CatchRadiusPx:  floatPtr(0),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 3}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase explicit zero baseFps rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						BaseFPS:        floatPtr(0),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 3}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase baseFps > 30 rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						BaseFPS:        floatPtr(31),
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 3}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step positive durationMs rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind:       "interactive",
					DurationMS: 1500,
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 20}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step negative durationMs rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind:       "interactive",
					DurationMS: -100,
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 20}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "interactive step quickAction rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					QuickAction: &protocol.PetQuickAction{
						Type:  "dismiss",
						Label: "退出",
					},
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 20}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_chase invalid cursorItemId rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					Kind: "interactive",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "cursor_chase",
						CursorItemID:   "BAD ITEM!",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "catch_count", Op: "gte", Value: 3}},
					},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "cursor_orbit NaN turns",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "cursor_orbit", MinTurns: math.NaN()}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "condition numeric op with string value",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Conditions = []protocol.PetRuleCondition{{VarKey: "feed_count", Op: "gte", Value: "three"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "effect inc_var missing delta",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.AfterEffects = []protocol.PetRuleEffect{{Type: "inc_var", VarKey: "feed_count"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "effect equip_item missing itemId",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.AfterEffects = []protocol.PetRuleEffect{{Type: "equip_item", Slot: "head"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "effect equip_item legacy hand slot rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.AfterEffects = []protocol.PetRuleEffect{{Type: "equip_item", Slot: "hand", ItemID: "sword_left"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "effect unequip_slot legacy hand slot rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.AfterEffects = []protocol.PetRuleEffect{{Type: "unequip_slot", Slot: "hand"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "effect equip_dropped_item legacy hand slot rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.AfterEffects = []protocol.PetRuleEffect{{Type: "equip_dropped_item", Slot: "hand"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "step equipItemIds exceeds max 5 rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{DurationMS: 1000, EquipItemIDs: []string{"i1", "i2", "i3", "i4", "i5", "i6"}}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "step equipItemIds blank entry rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{DurationMS: 1000, EquipItemIDs: []string{"hat_christmas", "   "}}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "step equipItemIds invalid slug rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{DurationMS: 1000, EquipItemIDs: []string{"BAD ITEM!"}}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "step invalid performanceId path traversal rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{DurationMS: 1000, PerformanceID: "../evil"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "step invalid performanceId uppercase rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{DurationMS: 1000, PerformanceID: "Perf_Happy"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "step invalid performanceId spaces rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{DurationMS: 1000, PerformanceID: "perf happy"}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "quickAction trigger_rule missing ruleId rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					DurationMS:  1000,
					QuickAction: &protocol.PetQuickAction{Type: "trigger_rule", Label: "触发"},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "quickAction trigger_rule invalid ruleId rejected",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Steps = []protocol.PetRuleStep{{
					DurationMS:  1000,
					QuickAction: &protocol.PetQuickAction{Type: "trigger_rule", RuleID: "INVALID RULE!", Label: "触发"},
				}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "schedule_time invalid 24:00",
			build: func() protocol.UpdatePetRulesRequest {
				r := baseRule()
				r.Triggers = []protocol.PetRuleTrigger{{Type: "schedule_time", Times: []string{"24:00"}}}
				return protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{r}}
			},
		},
		{
			name: "129 rules exceeds max 128",
			build: func() protocol.UpdatePetRulesRequest {
				list := make([]protocol.PetInteractionRule, MaxPetInteractionRules+1)
				for i := range list {
					r := baseRule()
					r.ID = fmt.Sprintf("rule-%03d", i)
					list[i] = r
				}
				return protocol.UpdatePetRulesRequest{Rules: list}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mgr.SaveRules(ctx, tc.build()); !errors.Is(err, ErrInvalidRule) {
				t.Fatalf("case %q: expected ErrInvalidRule, got %v", tc.name, err)
			}
		})
	}
}

type countingRulesStore struct {
	inner    *store.Store
	getCalls atomic.Int64
}

func (c *countingRulesStore) GetSetting(ctx context.Context, key string) (string, bool, error) {
	c.getCalls.Add(1)
	return c.inner.GetSetting(ctx, key)
}

func (c *countingRulesStore) SetSetting(ctx context.Context, key, value string) error {
	return c.inner.SetSetting(ctx, key, value)
}

func TestRulesSnapshotCacheZeroRepeatedStoreReadsAndDeepCopyIsolation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	counted := &countingRulesStore{inner: st}
	mgr := NewManager(root)
	mgr.SetSettingsStore(counted)

	rule := sampleValidRule("cache_sched", protocol.PetRuleTrigger{
		Type:  "schedule_time",
		Times: []string{"08:00", "12:00"},
	})
	rule.Steps = append(rule.Steps, protocol.PetRuleStep{
		Kind: "interactive",
		Interactive: &protocol.PetInteractiveStepConfig{
			Mode:           "tap_accelerate",
			DecayPerSec:    floatPtr(0),
			ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "energy", Op: "gte", Value: 15}},
		},
	})
	rule.AfterSteps = []protocol.PetRuleStep{
		{
			Kind:       "perform",
			DurationMS: 1500,
			QuickAction: &protocol.PetQuickAction{
				Type:  "dismiss",
				Label: "收尾",
			},
		},
	}
	saved, err := mgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{Rules: []protocol.PetInteractionRule{rule}})
	if err != nil {
		t.Fatalf("SaveRules failed: %v", err)
	}
	if got := counted.getCalls.Load(); got != 0 {
		t.Fatalf("SaveRules should populate cache without reading store, got %d reads", got)
	}

	// Repeated hot-path ListRules calls must hit the in-memory snapshot with zero SQLite reads.
	var first protocol.PetRuleListResponse
	for i := 0; i < 5; i++ {
		resp, listErr := mgr.ListRules(ctx)
		if listErr != nil {
			t.Fatalf("ListRules[%d] failed: %v", i, listErr)
		}
		if resp.VersionTag != saved.VersionTag || len(resp.Rules) != 1 {
			t.Fatalf("unexpected cached response[%d]: %+v", i, resp)
		}
		if i == 0 {
			first = resp
		}
	}
	if got := counted.getCalls.Load(); got != 0 {
		t.Fatalf("hot-path ListRules should perform 0 store reads after SaveRules, got %d", got)
	}

	// Mutating caller's returned slices/pointers must never corrupt the cached snapshot.
	first.Rules[0].Name = "mutated"
	first.Rules[0].Triggers[0].Times[0] = "99:99"
	first.Rules[0].Steps[0].EquipItemIDs[0] = "mutated_equip"
	first.Rules[0].Steps[0].QuickAction.Label = "mutated_label"
	*first.Rules[0].Steps[1].Interactive.BaseFPS = 29
	*first.Rules[0].Steps[1].Interactive.DecayPerSec = 9.9
	first.Rules[0].Steps[1].Interactive.ExitConditions[0].Value = 99
	*first.Rules[0].AfterEffects[0].Delta = 999
	first.Rules[0].AfterSteps[0].QuickAction.Label = "mutated_after"

	second, err := mgr.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules after mutation failed: %v", err)
	}
	if second.Rules[0].Name != rule.Name ||
		second.Rules[0].Triggers[0].Times[0] != "08:00" ||
		second.Rules[0].Steps[0].EquipItemIDs[0] != "hat_christmas" ||
		second.Rules[0].Steps[0].QuickAction.Label != "喂一口" ||
		*second.Rules[0].Steps[1].Interactive.BaseFPS != 6 ||
		*second.Rules[0].Steps[1].Interactive.DecayPerSec != 0 ||
		second.Rules[0].Steps[1].Interactive.ExitConditions[0].Value != 15 ||
		*second.Rules[0].AfterEffects[0].Delta != 1 ||
		second.Rules[0].AfterSteps[0].QuickAction.Label != "收尾" {
		t.Fatalf("cached snapshot was mutated by caller: %+v", second.Rules[0])
	}

	// Re-attaching store invalidates cache: next ListRules reads store once, subsequent call hits cache again.
	mgr.SetSettingsStore(counted)
	reloaded, err := mgr.ListRules(ctx)
	if err != nil || reloaded.VersionTag != saved.VersionTag {
		t.Fatalf("ListRules after SetSettingsStore failed: resp=%+v err=%v", reloaded, err)
	}
	if got := counted.getCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 store read after cache invalidation, got %d", got)
	}
	if _, err := mgr.ListRules(ctx); err != nil {
		t.Fatalf("second ListRules after reload failed: %v", err)
	}
	if got := counted.getCalls.Load(); got != 1 {
		t.Fatalf("expected subsequent ListRules to hit reloaded cache (1 total read), got %d", got)
	}

	// Corrupted JSON in store gracefully degrades to empty list without error,
	// and automatically recovers once default-rules.json appears on disk without needing cache reset.
	if err := st.SetSetting(ctx, settingKeyPetInteractionRules, "{corrupted-rules"); err != nil {
		t.Fatalf("seed corrupted rules json: %v", err)
	}
	mgr.SetSettingsStore(counted)
	degraded, err := mgr.ListRules(ctx)
	if err != nil || degraded.Rules == nil || len(degraded.Rules) != 0 {
		t.Fatalf("expected graceful empty degradation for corrupted store json, got %+v err=%v", degraded, err)
	}
	recoveredSeed, _ := json.Marshal(ruleBundlePayload{
		StateVars: sampleValidStateVars(),
		Rules: []protocol.PetInteractionRule{
			sampleValidRule("recovered_seed", protocol.PetRuleTrigger{Type: "poke"}),
		},
	})
	if err := os.WriteFile(filepath.Join(root, defaultRulesFileName), recoveredSeed, 0o644); err != nil {
		t.Fatalf("write recovered default-rules.json: %v", err)
	}
	recovered, err := mgr.ListRules(ctx)
	if err != nil || len(recovered.Rules) != 1 || recovered.Rules[0].ID != "recovered_seed" {
		t.Fatalf("expected automatic recovery from restored default-rules.json, got %+v err=%v", recovered, err)
	}
	// Legacy single-trigger / toySessions schema in store safely falls back to default-rules.json.
	legacyJSON := `{"stateVars":[],"rules":[{"id":"old_rule","name":"旧格式","enabled":true,"cooldownMs":1000,"weight":10,"trigger":{"type":"poke"},"steps":[{"durationMs":1000}]}],"toySessions":[]}`
	if err := st.SetSetting(ctx, settingKeyPetInteractionRules, legacyJSON); err != nil {
		t.Fatalf("seed legacy rules json: %v", err)
	}
	mgr.SetSettingsStore(counted)
	legacyFallback, err := mgr.ListRules(ctx)
	if err != nil || len(legacyFallback.Rules) != 1 || legacyFallback.Rules[0].ID != "recovered_seed" {
		t.Fatalf("expected legacy store json to safely fall back to default-rules.json, got %+v err=%v", legacyFallback, err)
	}
}

func TestCustomItemCategoriesAndInteractiveRulesRoundtrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr := NewManager(filepath.Join(root, "pet-assets"))
	mgr.SetSettingsStore(st)

	// Default list always returns the 3 built-in categories.
	initList, err := mgr.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(initList.Categories) != 3 {
		t.Fatalf("expected 3 builtin categories, got %+v", initList.Categories)
	}

	// Save custom categories ("weapon" and "tea") while preserving built-ins.
	savedCatsResp, err := mgr.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{
			{ID: "headwear", Label: "头饰", Icon: "🎀", Builtin: true},
			{ID: "food", Label: "食物", Icon: "🍙", Builtin: true},
			{ID: "toy", Label: "玩具", Icon: "🪁", Builtin: true},
			{ID: "weapon", Label: "兵器", Icon: "⚔️"},
			{ID: "tea", Label: "茶饮", Icon: "🍵"},
		},
	})
	if err != nil {
		t.Fatalf("SaveItemCategories: %v", err)
	}
	if len(savedCatsResp.Categories) != 5 {
		t.Fatalf("expected 5 categories, got %+v", savedCatsResp.Categories)
	}

	// Create an item using the custom category "weapon".
	pngBytes := makeTestPNG(t, 16, 16)
	item, err := mgr.CreateItem(ctx, CreateItemInput{
		ID:       "sword_custom",
		Name:     "长剑",
		Category: "weapon",
		Frames:   []UploadedFrame{{OrigFilename: "001.png", Data: pngBytes}},
	})
	if err != nil {
		t.Fatalf("CreateItem with custom category: %v", err)
	}
	if item.Category != "weapon" {
		t.Fatalf("expected item category weapon, got %q", item.Category)
	}

	// Deleting custom category "weapon" reassigns orphaned item safely to built-in "toy".
	if _, err := mgr.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{
			{ID: "tea", Label: "茶饮", Icon: "🍵"},
		},
	}); err != nil {
		t.Fatalf("SaveItemCategories removing weapon: %v", err)
	}
	afterDel, err := mgr.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems after delete: %v", err)
	}
	if len(afterDel.Categories) != 4 {
		t.Fatalf("expected 3 builtins + 1 custom category, got %+v", afterDel.Categories)
	}
	if len(afterDel.Items) != 1 || afterDel.Items[0].Category != "toy" {
		t.Fatalf("expected orphaned item reassigned to toy, got %+v", afterDel.Items)
	}

	// 4-stage interactive rules (all 3 modes) round-trip cleanly,
	// preserving explicit decayPerSec = 0 and cursor_chase.baseFps = 18 while defaulting omitted fields.
	zeroDecay := 0.0
	saved, err := mgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: sampleValidStateVars(),
		Rules: []protocol.PetInteractionRule{
			{
				ID:            "rule_hula_zero_decay",
				Name:          "加速呼啦圈（零衰减）",
				Enabled:       true,
				CooldownMS:    1000,
				Weight:        100,
				Triggers:      []protocol.PetRuleTrigger{{Type: "item_drop", ItemID: "toy_hula_hoop", Zone: "any"}},
				ConditionMode: "any",
				Conditions:    []protocol.PetRuleCondition{{VarKey: "feed_count", Op: "gte", Value: 0}},
				Steps: []protocol.PetRuleStep{
					{
						Kind:          "interactive",
						PerformanceID: "pose_hula_hoop",
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode:        "tap_accelerate",
							ExitMode:    "all",
							BaseFPS:     floatPtr(6),
							MaxFPS:      floatPtr(24),
							TapBoost:    floatPtr(2.4),
							DecayPerSec: &zeroDecay,
							ExitConditions: []protocol.PetInteractiveExitCondition{
								{Metric: "energy", Op: "gte", Value: 18},
								{Metric: "tap_count", Op: "gte", Value: 6},
							},
						},
					},
				},
				AfterEffects: []protocol.PetRuleEffect{{Type: "set_var", VarKey: "feed_count", Value: 0}},
				AfterSteps:   []protocol.PetRuleStep{{DurationMS: 2800, BubbleText: "转完呼啦圈啦！"}},
			},
			{
				ID:         "rule_hula_default_decay",
				Name:       "加速呼啦圈（默认衰减）",
				Enabled:    true,
				CooldownMS: 1000,
				Weight:     50,
				Triggers:   []protocol.PetRuleTrigger{{Type: "item_drop", ItemID: "toy_hula_hoop", Zone: "any"}},
				Steps: []protocol.PetRuleStep{
					{
						Kind: "interactive",
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode: "tap_accelerate",
							ExitConditions: []protocol.PetInteractiveExitCondition{
								{Metric: "elapsed_sec", Op: "gte", Value: 20},
							},
						},
					},
				},
			},
			{
				ID:         "rule_kite_multi_trigger",
				Name:       "跨屏遛风筝",
				Enabled:    true,
				CooldownMS: 1000,
				Weight:     100,
				Triggers: []protocol.PetRuleTrigger{
					{Type: "item_drop", ItemID: "toy_kite", Zone: "any"},
					{Type: "item_tease", ItemID: "toy_kite", Zone: "any"},
				},
				Steps: []protocol.PetRuleStep{
					{
						Kind:          "interactive",
						PerformanceID: "pose_run_side",
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode:          "cursor_chase",
							BaseFPS:       floatPtr(18),
							ChaseSpeedPx:  floatPtr(360),
							CatchRadiusPx: floatPtr(74),
							CursorItemID:  "toy_kite",
							ExitConditions: []protocol.PetInteractiveExitCondition{
								{Metric: "catch_count", Op: "gte", Value: 3},
								{Metric: "elapsed_sec", Op: "gte", Value: 45},
							},
						},
					},
				},
			},
			{
				ID:         "rule_sword_timed",
				Name:       "限时演出",
				Enabled:    true,
				CooldownMS: 1000,
				Weight:     100,
				Triggers:   []protocol.PetRuleTrigger{{Type: "item_drop", ItemID: "toy_sword_luanying", Zone: "any"}},
				Steps: []protocol.PetRuleStep{
					{
						Kind:         "interactive",
						EquipItemIDs: []string{"toy_sword_luanying"},
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode:          "timed_performance",
							AllowTapCombo: true,
							ExitConditions: []protocol.PetInteractiveExitCondition{
								{Metric: "elapsed_sec", Op: "gte", Value: 30},
								{Metric: "tap_count", Op: "gte", Value: 12},
							},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveRules with 4-stage interactive rules: %v", err)
	}
	if len(saved.Rules) != 4 {
		t.Fatalf("unexpected saved rules=%d", len(saved.Rules))
	}
	hulaZero := saved.Rules[0].Steps[0]
	if hulaZero.DurationMS != 0 || hulaZero.Interactive == nil ||
		hulaZero.Interactive.BaseFPS == nil || *hulaZero.Interactive.BaseFPS != 6 ||
		hulaZero.Interactive.DecayPerSec == nil || *hulaZero.Interactive.DecayPerSec != 0 {
		t.Fatalf("expected interactive durationMs=0 and explicit DecayPerSec=0 preserved, got %+v", hulaZero)
	}
	hulaDef := saved.Rules[1].Steps[0]
	if hulaDef.Interactive == nil ||
		hulaDef.Interactive.BaseFPS == nil || *hulaDef.Interactive.BaseFPS != 6 ||
		hulaDef.Interactive.MaxFPS == nil || *hulaDef.Interactive.MaxFPS != 24 ||
		hulaDef.Interactive.TapBoost == nil || *hulaDef.Interactive.TapBoost != 2.4 ||
		hulaDef.Interactive.DecayPerSec == nil || *hulaDef.Interactive.DecayPerSec != 1.2 ||
		hulaDef.Interactive.ExitMode != "any" {
		t.Fatalf("expected omitted tap_accelerate fields defaulted cleanly, got %+v", hulaDef.Interactive)
	}
	kiteInter := saved.Rules[2].Steps[0].Interactive
	if kiteInter.CursorItemID != "toy_kite" ||
		kiteInter.BaseFPS == nil || *kiteInter.BaseFPS != 18 ||
		kiteInter.ChaseSpeedPx == nil || *kiteInter.ChaseSpeedPx != 360 ||
		kiteInter.CatchRadiusPx == nil || *kiteInter.CatchRadiusPx != 74 {
		t.Fatalf("expected cursor_chase BaseFPS=18, ChaseSpeedPx, CatchRadiusPx & CursorItemID preserved, got %+v", kiteInter)
	}
	swordInter := saved.Rules[3].Steps[0].Interactive
	if !swordInter.AllowTapCombo {
		t.Fatalf("expected timed_performance AllowTapCombo preserved, got %+v", swordInter)
	}

	// Fresh manager reloads persisted 4-stage rules identically (preserving explicit zero & cursor_chase.baseFps=18).
	mgr2 := NewManager(filepath.Join(root, "pet-assets"))
	mgr2.SetSettingsStore(st)
	reloaded, err := mgr2.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules reload: %v", err)
	}
	if len(reloaded.Rules) != 4 {
		t.Fatalf("reloaded mismatch: rules=%d", len(reloaded.Rules))
	}

	// Legacy persisted JSON containing removed step visual fields (expression/motionGroup/poseAnimationId/propOverlayIds/stageEffect)
	// and removed locomotionRunAnimationId / armSwingSpeed must load cleanly without error.
	legacyJSON := `{"stateVars":[],"locomotionRunAnimationId":"pose_legacy_run","rules":[{"id":"rule_walk_pose","name":"散步配演出","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"move","performanceId":"perf_walk_cycle","expression":"happy","motionGroup":"Walk","poseAnimationId":"pose_walk_cycle","propOverlayIds":["prop_star"],"stageEffect":"bounce","move":{"mode":"horizontal","direction":"random","speedPx":120,"durationMs":3000}}]},{"id":"rule_legacy_timed","name":"旧挥臂字段兼容","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"interactive","interactive":{"mode":"timed_performance","exitMode":"any","exitConditions":[{"metric":"elapsed_sec","op":"gte","value":3}],"allowTapCombo":true,"armSwingSpeed":1.5}}]}]}`
	if err := st.SetSetting(ctx, settingKeyPetInteractionRules, legacyJSON); err != nil {
		t.Fatalf("seed legacy rules json: %v", err)
	}
	mgr3 := NewManager(filepath.Join(root, "pet-assets"))
	mgr3.SetSettingsStore(st)
	legacyLoaded, err := mgr3.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules with legacy keys: %v", err)
	}
	if len(legacyLoaded.Rules) != 2 || len(legacyLoaded.Rules[0].Steps) != 1 ||
		legacyLoaded.Rules[0].Steps[0].Kind != "move" ||
		legacyLoaded.Rules[0].Steps[0].PerformanceID != "perf_walk_cycle" {
		t.Fatalf("expected move step performanceId preserved from legacy payload, got %+v", legacyLoaded.Rules)
	}
	if reloaded.Rules[0].Steps[0].Interactive == nil || reloaded.Rules[0].Steps[0].Interactive.DecayPerSec == nil || *reloaded.Rules[0].Steps[0].Interactive.DecayPerSec != 0 {
		t.Fatalf("expected reloaded DecayPerSec=0 preserved, got %+v", reloaded.Rules[0].Steps[0].Interactive)
	}
	if reloaded.Rules[2].Steps[0].Interactive == nil || reloaded.Rules[2].Steps[0].Interactive.BaseFPS == nil || *reloaded.Rules[2].Steps[0].Interactive.BaseFPS != 18 {
		t.Fatalf("expected reloaded cursor_chase.baseFps=18 preserved, got %+v", reloaded.Rules[2].Steps[0].Interactive)
	}
	if reloaded.Rules[0].ConditionMode != "any" || len(reloaded.Rules[2].Triggers) != 2 || len(reloaded.Rules[0].AfterSteps) != 1 {
		t.Fatalf("reloaded 4-stage fields mismatch: r0=%+v r2=%+v", reloaded.Rules[0], reloaded.Rules[2])
	}
}

func TestEquipSlotsAndStepEquipItemIDsContract(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr := NewManager(filepath.Join(root, "pet-assets"))
	mgr.SetSettingsStore(st)

	saved, err := mgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		Rules: []protocol.PetInteractionRule{
			{
				ID:         "dual_hand_rule",
				Name:       "双手槽位与多件临时穿戴",
				Enabled:    true,
				CooldownMS: 1000,
				Weight:     10,
				Triggers:   []protocol.PetRuleTrigger{{Type: "poke"}},
				Steps: []protocol.PetRuleStep{
					{
						Kind:         "perform",
						DurationMS:   1200,
						EquipItemIDs: []string{" hat_christmas ", "sword_left", "sword_right", "sword_left", "cape_back"},
					},
					{
						Kind:         "interactive",
						EquipItemIDs: []string{"item_1", "item_2", "item_3", "item_4", "item_5"},
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode:           "timed_performance",
							ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 5}},
						},
					},
					{
						Kind:         "perform",
						DurationMS:   800,
						EquipItemIDs: []string{},
					},
				},
				AfterEffects: []protocol.PetRuleEffect{
					{Type: "equip_item", Slot: "left_hand", ItemID: "sword_left", Mode: "manual"},
					{Type: "equip_item", Slot: "right_hand", ItemID: "sword_right", Mode: "day"},
					{Type: "unequip_slot", Slot: "left_hand"},
					{Type: "equip_dropped_item", Slot: "right_hand", Mode: "manual"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveRules with left_hand/right_hand and equipItemIds failed: %v", err)
	}
	gotSteps := saved.Rules[0].Steps
	wantDedup := []string{"hat_christmas", "sword_left", "sword_right", "cape_back"}
	if !reflect.DeepEqual(gotSteps[0].EquipItemIDs, wantDedup) {
		t.Fatalf("expected trimmed/deduped equipItemIds %v, got %v", wantDedup, gotSteps[0].EquipItemIDs)
	}
	wantMaxFive := []string{"item_1", "item_2", "item_3", "item_4", "item_5"}
	if !reflect.DeepEqual(gotSteps[1].EquipItemIDs, wantMaxFive) {
		t.Fatalf("expected 5 interactive equipItemIds %v, got %v", wantMaxFive, gotSteps[1].EquipItemIDs)
	}
	if gotSteps[2].EquipItemIDs != nil {
		t.Fatalf("expected empty equipItemIds normalized to nil, got %#v", gotSteps[2].EquipItemIDs)
	}

	// Strict JSON decoding (matching HTTP decodeJSONBody) must reject legacy singular equipItemId.
	legacyPayload := `{"rules":[{"id":"legacy_step","name":"旧单选","enabled":true,"cooldownMs":0,"weight":1,"triggers":[{"type":"poke"}],"steps":[{"durationMs":1000,"equipItemId":"hat_christmas"}]}]}`
	dec := json.NewDecoder(strings.NewReader(legacyPayload))
	dec.DisallowUnknownFields()
	var decoded protocol.UpdatePetRulesRequest
	if decErr := dec.Decode(&decoded); decErr == nil {
		t.Fatalf("expected strict JSON decode to reject legacy equipItemId field")
	}
}

func TestCanonicalSampleRulesValidInGo(t *testing.T) {
	samplePath := filepath.Join("..", "..", "..", "frontend", "packages", "shared", "src", "testdata", "sample-rules.json")
	raw, err := os.ReadFile(samplePath)
	if err != nil {
		t.Fatalf("read canonical sample-rules.json (%s): %v", samplePath, err)
	}

	parsed, err := parseRuleBundlePayload(raw)
	if err != nil {
		t.Fatalf("parseRuleBundlePayload(sample-rules.json): %v", err)
	}
	normVars, normRules, err := validateAndNormalizeRuleBundle(
		parsed.StateVars,
		parsed.Rules,
	)
	if err != nil {
		t.Fatalf("validateAndNormalizeRuleBundle(sample-rules.json): %v", err)
	}
	if len(normVars) == 0 || len(normRules) == 0 {
		t.Fatalf("expected non-empty canonical sample-rules.json, got stateVars=%d rules=%d", len(normVars), len(normRules))
	}
	sawPoke := false
	for _, r := range normRules {
		for _, tr := range r.Triggers {
			if tr.Type == "poke" {
				sawPoke = true
			}
		}
	}
	if !sawPoke {
		t.Fatalf("expected canonical sample-rules.json to include at least one \"poke\" trigger")
	}

	// Cold start loading via NewManager from a temp directory containing the canonical JSON.
	seedDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(seedDir, defaultRulesFileName), raw, 0o644); err != nil {
		t.Fatalf("write temp default-rules.json: %v", err)
	}
	mgr := NewManager(seedDir)
	loaded, err := mgr.ListRules(context.Background())
	if err != nil {
		t.Fatalf("NewManager cold-start ListRules: %v", err)
	}
	if len(loaded.StateVars) != len(normVars) || len(loaded.Rules) != len(normRules) {
		t.Fatalf(
			"cold-start ListRules mismatch: got stateVars=%d rules=%d, want stateVars=%d rules=%d",
			len(loaded.StateVars), len(loaded.Rules), len(normVars), len(normRules),
		)
	}
	for i := range normRules {
		if loaded.Rules[i].ID != normRules[i].ID {
			t.Fatalf("cold-start rule[%d].ID = %q, want %q", i, loaded.Rules[i].ID, normRules[i].ID)
		}
	}
}

func TestMoveStepValidationAndCloneIsolation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr := NewManager(filepath.Join(root, "pet-assets"))
	mgr.SetSettingsStore(st)
	saved, err := mgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		Rules: []protocol.PetInteractionRule{
			{
				ID:         "idle_stroll_both_phases",
				Name:       "桌面溜达测试",
				Enabled:    true,
				CooldownMS: 3000,
				Weight:     4,
				Triggers:   []protocol.PetRuleTrigger{{Type: "idle_interval", IntervalMS: 45000}},
				Steps: []protocol.PetRuleStep{
					{
						Kind:          "move",
						PerformanceID: "perf_walk_loop",
						EquipItemIDs:  []string{"hat_beret"},
						VoiceSlot:     "giggle",
						BubbleText:    "出去溜达一下~",
						Move: &protocol.PetMoveStepConfig{
							Mode:          "horizontal",
							SpeedPx:       newFloat64Ptr(135.567),
							DurationMS:    4200,
							MinDistancePx: newFloat64Ptr(120),
							MaxDistancePx: newFloat64Ptr(420),
						},
					},
				},
				AfterSteps: []protocol.PetRuleStep{
					{
						Kind:       "move",
						BubbleText: "斜着晃一圈~",
						Move: &protocol.PetMoveStepConfig{
							Mode:          "plane_2d",
							Direction:     "random",
							MotionStyle:   "hop",
							MinDistancePx: newFloat64Ptr(80),
							MaxDistancePx: newFloat64Ptr(300),
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveRules with valid move steps failed: %v", err)
	}

	activeMove := saved.Rules[0].Steps[0]
	if activeMove.Kind != "move" || activeMove.DurationMS != 0 || activeMove.Move == nil {
		t.Fatalf("unexpected active move step: %+v", activeMove)
	}
	if activeMove.Move.Mode != "horizontal" || activeMove.Move.Direction != "random" ||
		activeMove.Move.MotionStyle != "glide" ||
		activeMove.Move.SpeedPx == nil || *activeMove.Move.SpeedPx != 135.57 ||
		activeMove.Move.DurationMS != 4200 ||
		activeMove.Move.MinDistancePx == nil || *activeMove.Move.MinDistancePx != 120 ||
		activeMove.Move.MaxDistancePx == nil || *activeMove.Move.MaxDistancePx != 420 {
		t.Fatalf("unexpected normalized horizontal move config: %+v", activeMove.Move)
	}
	if activeMove.PerformanceID != "perf_walk_loop" ||
		activeMove.VoiceSlot != "giggle" || activeMove.BubbleText != "出去溜达一下~" ||
		!reflect.DeepEqual(activeMove.EquipItemIDs, []string{"hat_beret"}) {
		t.Fatalf("expected accompaniments preserved on move step, got %+v", activeMove)
	}

	afterMove := saved.Rules[0].AfterSteps[0]
	if afterMove.Kind != "move" || afterMove.Move == nil || afterMove.Move.Mode != "plane_2d" || afterMove.Move.Direction != "" || afterMove.Move.MotionStyle != "hop" || afterMove.Move.DurationMS != 0 || afterMove.Move.SpeedPx != nil {
		t.Fatalf("unexpected normalized afterSteps plane_2d move config: %+v", afterMove.Move)
	}

	// Mutating returned Move pointers must not corrupt cached snapshot.
	*saved.Rules[0].Steps[0].Move.SpeedPx = 999
	*saved.Rules[0].Steps[0].Move.MinDistancePx = 999
	saved.Rules[0].Steps[0].Move.Mode = "mutated"
	reloaded, err := mgr.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules after mutation failed: %v", err)
	}
	gotMove := reloaded.Rules[0].Steps[0].Move
	if gotMove == nil || gotMove.Mode != "horizontal" || *gotMove.SpeedPx != 135.57 || *gotMove.MinDistancePx != 120 {
		t.Fatalf("cache isolation broken for Move config: %+v", gotMove)
	}

	// Validation rejection matrix.
	baseRule := func(steps, afterSteps []protocol.PetRuleStep) protocol.UpdatePetRulesRequest {
		return protocol.UpdatePetRulesRequest{
			Rules: []protocol.PetInteractionRule{{
				ID:         "bad_move_rule",
				Name:       "非法移动步骤",
				Enabled:    true,
				CooldownMS: 0,
				Weight:     1,
				Triggers:   []protocol.PetRuleTrigger{{Type: "poke"}},
				Steps:      steps,
				AfterSteps: afterSteps,
			}},
		}
	}

	badCases := []struct {
		name string
		req  protocol.UpdatePetRulesRequest
	}{
		{
			name: "move missing config",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move"}}, nil),
		},
		{
			name: "move with outer durationMs",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", DurationMS: 2000, Move: &protocol.PetMoveStepConfig{Mode: "horizontal"}}}, nil),
		},
		{
			name: "move invalid motionStyle",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", MotionStyle: "fly"}}}, nil),
		},
		{
			name: "move with quickAction",
			req: baseRule([]protocol.PetRuleStep{{
				Kind:        "move",
				QuickAction: &protocol.PetQuickAction{Type: "dismiss", Label: "好"},
				Move:        &protocol.PetMoveStepConfig{Mode: "horizontal"},
			}}, nil),
		},
		{
			name: "move with interactive",
			req: baseRule([]protocol.PetRuleStep{{
				Kind: "move",
				Interactive: &protocol.PetInteractiveStepConfig{
					Mode:           "timed_performance",
					ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 5}},
				},
				Move: &protocol.PetMoveStepConfig{Mode: "horizontal"},
			}}, nil),
		},
		{
			name: "perform with move config",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "perform", DurationMS: 1000, Move: &protocol.PetMoveStepConfig{Mode: "horizontal"}}}, nil),
		},
		{
			name: "interactive with move config",
			req: baseRule([]protocol.PetRuleStep{{
				Kind: "interactive",
				Interactive: &protocol.PetInteractiveStepConfig{
					Mode:           "timed_performance",
					ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 5}},
				},
				Move: &protocol.PetMoveStepConfig{Mode: "horizontal"},
			}}, nil),
		},
		{
			name: "invalid move mode",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "vertical"}}}, nil),
		},
		{
			name: "invalid horizontal direction",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", Direction: "up"}}}, nil),
		},
		{
			name: "plane_2d forbids left direction",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "plane_2d", Direction: "left"}}}, nil),
		},
		{
			name: "speed below min",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", SpeedPx: newFloat64Ptr(39)}}}, nil),
		},
		{
			name: "speed above max",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", SpeedPx: newFloat64Ptr(421)}}}, nil),
		},
		{
			name: "speed NaN",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", SpeedPx: newFloat64Ptr(math.NaN())}}}, nil),
		},
		{
			name: "move duration below min",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", DurationMS: 999}}}, nil),
		},
		{
			name: "move duration above max",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", DurationMS: 30001}}}, nil),
		},
		{
			name: "minDistance below min",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", MinDistancePx: newFloat64Ptr(30)}}}, nil),
		},
		{
			name: "maxDistance above max",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", MaxDistancePx: newFloat64Ptr(2001)}}}, nil),
		},
		{
			name: "minDistance greater than maxDistance",
			req:  baseRule([]protocol.PetRuleStep{{Kind: "move", Move: &protocol.PetMoveStepConfig{Mode: "horizontal", MinDistancePx: newFloat64Ptr(400), MaxDistancePx: newFloat64Ptr(200)}}}, nil),
		},
		{
			name: "afterSteps still rejects interactive",
			req: baseRule(nil, []protocol.PetRuleStep{{
				Kind: "interactive",
				Interactive: &protocol.PetInteractiveStepConfig{
					Mode:           "timed_performance",
					ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 5}},
				},
			}}),
		},
	}

	for _, tc := range badCases {
		if _, err := mgr.SaveRules(ctx, tc.req); !errors.Is(err, ErrInvalidRule) {
			t.Fatalf("case %q: expected ErrInvalidRule, got %v", tc.name, err)
		}
	}
}

func TestDesktopStateTriggerAndUntilStateExitValidation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr := NewManager(filepath.Join(root, "pet-assets"))
	mgr.SetSettingsStore(st)

	makeReq := func(triggers []protocol.PetRuleTrigger, steps []protocol.PetRuleStep, afterSteps []protocol.PetRuleStep) protocol.UpdatePetRulesRequest {
		return protocol.UpdatePetRulesRequest{
			Rules: []protocol.PetInteractionRule{{
				ID:         "desktop_state_rule",
				Name:       "桌面状态测试规则",
				Enabled:    true,
				CooldownMS: 0,
				Weight:     10,
				Triggers:   triggers,
				Steps:      steps,
				AfterSteps: afterSteps,
			}},
		}
	}

	// 1. All 5 desktopState values are accepted with fixed duration (and "fixed" normalizes to "").
	for _, state := range []string{"edge_peek", "snapped_bottom", "airborne", "landed", "landed_hard"} {
		res, err := mgr.SaveRules(ctx, makeReq(
			[]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: state}},
			[]protocol.PetRuleStep{{Kind: "perform", DurationMode: "fixed", DurationMS: 2000, PerformanceID: "perf_happy"}},
			nil,
		))
		if err != nil {
			t.Fatalf("desktopState %q expected success, got %v", state, err)
		}
		if len(res.Rules) != 1 || res.Rules[0].Triggers[0].DesktopState != state {
			t.Fatalf("desktopState %q not preserved: %+v", state, res.Rules)
		}
		if res.Rules[0].Steps[0].DurationMode != "" {
			t.Fatalf("expected durationMode \"fixed\" to normalize to \"\", got %q", res.Rules[0].Steps[0].DurationMode)
		}
	}

	// 2. until_state_exit accepted on the LAST active step with sustained triggers (while afterSteps uses fixed).
	sustainedTriggers := []protocol.PetRuleTrigger{
		{Type: "desktop_state", DesktopState: "edge_peek"},
		{Type: "desktop_state", DesktopState: "snapped_bottom"},
		{Type: "desktop_state", DesktopState: "airborne"},
		{Type: "ai_chat_state", AIState: "thinking"},
	}
	res, err := mgr.SaveRules(ctx, makeReq(
		sustainedTriggers,
		[]protocol.PetRuleStep{
			{Kind: "perform", DurationMS: 1200, BubbleText: "先看一眼"},
			{Kind: "perform", DurationMode: "until_state_exit", PerformanceID: "peek_loop"},
		},
		[]protocol.PetRuleStep{
			{Kind: "perform", DurationMS: 1500, PerformanceID: "perf_calm"},
		},
	))
	if err != nil {
		t.Fatalf("expected sustained triggers + final-step until_state_exit to succeed, got %v", err)
	}
	if res.Rules[0].Steps[1].DurationMode != "until_state_exit" || res.Rules[0].Steps[1].DurationMS != 0 {
		t.Fatalf("expected step[1] until_state_exit with durationMs=0, got %+v", res.Rules[0].Steps[1])
	}
	if res.Rules[0].AfterSteps[0].DurationMode != "" || res.Rules[0].AfterSteps[0].DurationMS != 1500 {
		t.Fatalf("expected afterSteps[0] fixed with durationMs=1500, got %+v", res.Rules[0].AfterSteps[0])
	}

	// 3. Invalid cases.
	badCases := []struct {
		name string
		req  protocol.UpdatePetRulesRequest
	}{
		{
			name: "missing desktopState",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "desktop_state"}}, []protocol.PetRuleStep{{DurationMS: 1500}}, nil),
		},
		{
			name: "invalid desktopState",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "flying"}}, []protocol.PetRuleStep{{DurationMS: 1500}}, nil),
		},
		{
			name: "desktopState on non-desktop_state trigger",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "manual_play", DesktopState: "edge_peek"}}, []protocol.PetRuleStep{{DurationMS: 1500}}, nil),
		},
		{
			name: "until_state_exit on landed",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "landed"}}, []protocol.PetRuleStep{{DurationMode: "until_state_exit"}}, nil),
		},
		{
			name: "until_state_exit on landed_hard",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "landed_hard"}}, []protocol.PetRuleStep{{DurationMode: "until_state_exit"}}, nil),
		},
		{
			name: "until_state_exit on mixed sustained + manual_play",
			req: makeReq(
				[]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}, {Type: "manual_play"}},
				[]protocol.PetRuleStep{{DurationMode: "until_state_exit"}},
				nil,
			),
		},
		{
			name: "until_state_exit on non-final active step",
			req: makeReq(
				[]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}},
				[]protocol.PetRuleStep{
					{Kind: "perform", DurationMode: "until_state_exit", PerformanceID: "peek_loop"},
					{Kind: "perform", DurationMS: 1200, BubbleText: "不会走到这里"},
				},
				nil,
			),
		},
		{
			name: "until_state_exit in afterSteps",
			req: makeReq(
				[]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}},
				[]protocol.PetRuleStep{{Kind: "perform", DurationMS: 1200}},
				[]protocol.PetRuleStep{{Kind: "perform", DurationMode: "until_state_exit", PerformanceID: "perf_calm"}},
			),
		},
		{
			name: "until_state_exit with non-zero durationMs",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}}, []protocol.PetRuleStep{{DurationMode: "until_state_exit", DurationMS: 2000}}, nil),
		},
		{
			name: "invalid durationMode",
			req:  makeReq([]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}}, []protocol.PetRuleStep{{DurationMode: "forever", DurationMS: 2000}}, nil),
		},
		{
			name: "durationMode on move step",
			req: makeReq(
				[]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}},
				[]protocol.PetRuleStep{{Kind: "move", DurationMode: "until_state_exit", Move: &protocol.PetMoveStepConfig{Mode: "horizontal"}}},
				nil,
			),
		},
		{
			name: "durationMode on interactive step",
			req: makeReq(
				[]protocol.PetRuleTrigger{{Type: "desktop_state", DesktopState: "edge_peek"}},
				[]protocol.PetRuleStep{{
					Kind:         "interactive",
					DurationMode: "until_state_exit",
					Interactive: &protocol.PetInteractiveStepConfig{
						Mode:           "timed_performance",
						ExitConditions: []protocol.PetInteractiveExitCondition{{Metric: "elapsed_sec", Op: "gte", Value: 5}},
					},
				}},
				nil,
			),
		},
	}
	for _, tc := range badCases {
		if _, err := mgr.SaveRules(ctx, tc.req); !errors.Is(err, ErrInvalidRule) {
			t.Fatalf("case %q: expected ErrInvalidRule, got %v", tc.name, err)
		}
	}
}

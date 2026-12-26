package engine

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"muxiaokui-companion/internal/protocol"
)

func TestValidateDSHProviderSaveRequestMatrix(t *testing.T) {
	valid := protocol.UpdateDSHProviderRequest{
		Models: []protocol.DSHModelEntry{
			{ID: "m1", ContextWindow: 131072, MaxTokens: 8192, ReasoningEfforts: json.RawMessage(`{"low":"low","high":"high"}`)},
			{ID: "m2", ReasoningEfforts: json.RawMessage("null")},
			{ID: "m3", ReasoningEfforts: json.RawMessage("false")},
			{ID: "m4"},
		},
	}
	if err := validateDSHProviderSaveRequest(valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	cases := []struct {
		name string
		req  protocol.UpdateDSHProviderRequest
		want string
	}{
		{"context window out of range", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", ContextWindow: 1024}}}, "上下文窗口"},
		{"max tokens out of range", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", MaxTokens: 64}}}, "最大输出"},
		{"max tokens not below context window", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", ContextWindow: 4096, MaxTokens: 4096}}}, "最大输出必须小于上下文窗口"},
		{"blank wire value", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage(`{"high":""}`)}}}, "不能为空"},
		{"unknown level", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage(`{"turbo":"turbo"}`)}}}, "未知档位"},
		{"off only", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage(`{"off":null}`)}}}, "Off 以外的档位"},
		{"non-off null value", protocol.UpdateDSHProviderRequest{Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage(`{"high":null}`)}}}, "必须填写 API 参数值"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateDSHProviderSaveRequest(tc.req)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestSameModelSelectionNarrowsByReasoningEffort(t *testing.T) {
	got := protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "max"}
	if !sameModelSelection(protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash"}, got) {
		t.Fatalf("empty wanted effort must match any effort")
	}
	if !sameModelSelection(protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "max"}, got) {
		t.Fatalf("equal effort must match")
	}
	if sameModelSelection(protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "high"}, got) {
		t.Fatalf("different effort must not match")
	}
	if sameModelSelection(protocol.DSHModelSelection{Provider: "other", Model: "deepseek-flash"}, got) {
		t.Fatalf("different provider must not match")
	}
}

type settleSequenceHost struct {
	mu       sync.Mutex
	sequence []protocol.DSHModelSelection
	calls    int
}

func (h *settleSequenceHost) Client() DSHClient             { return nil }
func (h *settleSequenceHost) WorkDir() string               { return "." }
func (h *settleSequenceHost) Restart(context.Context) error { return nil }

func (h *settleSequenceHost) Status(_ context.Context, activeSessionID string) protocol.DSHStatusResponse {
	h.mu.Lock()
	idx := h.calls
	if idx >= len(h.sequence) {
		idx = len(h.sequence) - 1
	}
	sel := h.sequence[idx]
	h.calls++
	h.mu.Unlock()
	return protocol.DSHStatusResponse{
		State:           "ready",
		ActiveSessionID: activeSessionID,
		DefaultModel:    &sel,
		Plugins:         []protocol.DSHPluginStatusView{},
	}
}

func (h *settleSequenceHost) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

func TestWaitDefaultModelSettledWaitsForReasoningEffort(t *testing.T) {
	host := &settleSequenceHost{sequence: []protocol.DSHModelSelection{
		{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "high"},
		{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "max"},
	}}
	svc := NewChatService(host, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)
	want := protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "max"}
	st := svc.waitDefaultModelSettled(context.Background(), want)
	if st.DefaultModel == nil || st.DefaultModel.ReasoningEffort != "max" || st.DefaultModel.Provider != want.Provider {
		t.Fatalf("expected settled selection with effort max, got %+v", st.DefaultModel)
	}
	if host.callCount() < 2 {
		t.Fatalf("expected polling until the effort converges, calls=%d", host.callCount())
	}
}

func TestWaitDefaultModelSettledWithoutWantedEffortMatchesLegacy(t *testing.T) {
	host := &settleSequenceHost{sequence: []protocol.DSHModelSelection{
		{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "high"},
	}}
	svc := NewChatService(host, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)
	st := svc.waitDefaultModelSettled(context.Background(), protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash"})
	if st.DefaultModel == nil || st.DefaultModel.Model != "deepseek-flash" {
		t.Fatalf("expected legacy provider/model match, got %+v", st.DefaultModel)
	}
	if host.callCount() != 1 {
		t.Fatalf("expected first poll to settle without a wanted effort, calls=%d", host.callCount())
	}
}

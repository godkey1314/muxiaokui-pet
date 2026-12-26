package engine

import (
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
)

// validateDSHProviderSaveRequest validates the editable model entries of one provider save: the
// contextWindow/maxTokens ranges plus the reasoningEfforts contract DSH enforces when it
// materializes pi-ai models. reasoningEfforts is three-state: absent keeps the stored value,
// null clears it, false or a level map is written as given.
func validateDSHProviderSaveRequest(req protocol.UpdateDSHProviderRequest) error {
	for _, m := range req.Models {
		if m.ContextWindow < 0 || (m.ContextWindow > 0 && (m.ContextWindow < 2048 || m.ContextWindow > 2097152)) {
			return fmt.Errorf("%w: 模型 %s 上下文窗口必须在 2048 到 2097152 之间", ErrInvalidArgument, strings.TrimSpace(m.ID))
		}
		if m.MaxTokens < 0 || (m.MaxTokens > 0 && (m.MaxTokens < 128 || m.MaxTokens > 262144)) {
			return fmt.Errorf("%w: 模型 %s 最大输出必须在 128 到 262144 之间", ErrInvalidArgument, strings.TrimSpace(m.ID))
		}
		if m.ContextWindow > 0 && m.MaxTokens > 0 && m.MaxTokens >= m.ContextWindow {
			return fmt.Errorf("%w: 模型 %s 最大输出必须小于上下文窗口", ErrInvalidArgument, strings.TrimSpace(m.ID))
		}
		if err := dsh.ValidateModelReasoningEfforts(strings.TrimSpace(m.ID), m.ReasoningEfforts); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidArgument, err.Error())
		}
	}
	return nil
}

// sameModelSelection reports whether a reported default model selection satisfies the wanted one.
// A non-empty want.ReasoningEffort narrows the match to the same effort; an empty one keeps the
// legacy provider/model equality.
func sameModelSelection(want, got protocol.DSHModelSelection) bool {
	if got.Provider != want.Provider || got.Model != want.Model {
		return false
	}
	return want.ReasoningEffort == "" || got.ReasoningEffort == want.ReasoningEffort
}

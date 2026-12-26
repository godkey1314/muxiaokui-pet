package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

type SettingsNamespaceView struct {
	Ns           string          `json:"ns"`
	AutoGenerate bool            `json:"autoGenerate"`
	Value        json.RawMessage `json:"value"`
	User         json.RawMessage `json:"user,omitempty"`
	Revision     int             `json:"revision"`
}

type SettingsDescribeValue struct {
	Writable    bool                    `json:"writable"`
	HasDocument bool                    `json:"hasDocument"`
	Namespaces  []SettingsNamespaceView `json:"namespaces"`
}

type SettingsPathOp struct {
	Op    string   `json:"op"` // set | unset
	Path  []string `json:"path"`
	Value any      `json:"value,omitempty"`
}

type CredentialInfo struct {
	Ref        string `json:"ref,omitempty"`
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"`
	Writable   bool   `json:"writable,omitempty"`
	Masked     string `json:"masked,omitempty"`
}

func (c *Client) DescribeSettings(ctx context.Context) (SettingsDescribeValue, error) {
	var out SettingsDescribeValue
	if err := c.CallRPC(ctx, "settings/describe", nil, &out); err != nil {
		return SettingsDescribeValue{}, err
	}
	return out, nil
}

func (c *Client) MutateSettings(ctx context.Context, ns string, ops []SettingsPathOp, expectedRevision *int) (SettingsNamespaceView, error) {
	args := map[string]any{
		"ns":  ns,
		"ops": ops,
	}
	if expectedRevision != nil {
		args["expectedRevision"] = *expectedRevision
	}
	var out SettingsNamespaceView
	if err := c.CallRPC(ctx, "settings/mutate", args, &out); err != nil {
		return SettingsNamespaceView{}, err
	}
	return out, nil
}

func (c *Client) UpdateSettings(ctx context.Context, ns string, patch map[string]any, expectedRevision *int) (SettingsNamespaceView, error) {
	args := map[string]any{
		"ns":    ns,
		"patch": patch,
	}
	if expectedRevision != nil {
		args["expectedRevision"] = *expectedRevision
	}
	var out SettingsNamespaceView
	if err := c.CallRPC(ctx, "settings/update", args, &out); err != nil {
		return SettingsNamespaceView{}, err
	}
	return out, nil
}

func (c *Client) DescribeCredentials(ctx context.Context, refs []string) ([]CredentialInfo, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	// CredentialsController caps batch size at 64 refs and returns a JSON object map keyed by ref name.
	out := make([]CredentialInfo, 0, len(refs))
	for start := 0; start < len(refs); start += 64 {
		end := start + 64
		if end > len(refs) {
			end = len(refs)
		}
		var batch map[string]CredentialInfo
		if err := c.CallRPC(ctx, "credentials/describe", map[string]any{"refs": refs[start:end]}, &batch); err != nil {
			return nil, err
		}
		for ref, info := range batch {
			if info.Ref == "" {
				info.Ref = ref
			}
			out = append(out, info)
		}
	}
	return out, nil
}

func (c *Client) SetCredential(ctx context.Context, ref, value string) error {
	return c.CallRPC(ctx, "credentials/set", map[string]any{
		"ref":   ref,
		"value": value,
	}, nil)
}

func (c *Client) UnsetCredential(ctx context.Context, ref string) error {
	return c.CallRPC(ctx, "credentials/unset", map[string]any{
		"ref": ref,
	}, nil)
}

// SaveProvider writes provider profile settings via DSH native `settings/mutate` and write-only `credentials/set|unset`.
func (c *Client) SaveProvider(ctx context.Context, providerID string, req protocol.UpdateDSHProviderRequest) error {
	routeID := strings.TrimSpace(providerID)
	if routeID == "" || !reValidRoute.MatchString(routeID) {
		return fmt.Errorf("%w: 提供方标识格式无效", ErrInvalidInput)
	}

	// Authoritatively resolve settingsNs and path from DSH configurable providers; never allow caller-supplied
	// settingsNs to write arbitrary non-LLM namespaces such as soul-md.
	configurable, err := c.ListConfigurableProviders(ctx)
	if err != nil {
		return fmt.Errorf("list configurable providers: %w", err)
	}
	settingsNs := "llm-pi-ai"
	var settingsPath []string
	var matchedCP ConfigurableProvider
	isBuiltIn := false
	for _, cp := range configurable {
		if cp.Provider == routeID {
			settingsNs = cp.SettingsNs
			settingsPath = append([]string(nil), cp.SettingsPath...)
			matchedCP = cp
			isBuiltIn = !cp.Declared
			break
		}
	}
	if settingsPath == nil && matchedCP.Provider == "" {
		settingsNs = "llm-pi-ai"
		settingsPath = []string{"providers", routeID}
	}
	if settingsNs != "llm-pi-ai" && !strings.HasPrefix(settingsNs, "llm-") {
		return fmt.Errorf("%w: 拒绝修改非模型命名空间 %q", ErrInvalidInput, settingsNs)
	}

	apiKeyEnv := strings.TrimSpace(req.APIKeyEnv)
	if apiKeyEnv == "" {
		if matchedCP.Provider != "" {
			apiKeyEnv = resolveDefaultAPIKeyEnv(matchedCP)
		} else {
			apiKeyEnv = defaultAPIKeyEnv(routeID)
		}
	}
	if !validCredRef(apiKeyEnv) {
		return fmt.Errorf("%w: 凭据变量名 %q 格式无效", ErrInvalidInput, apiKeyEnv)
	}

	if req.Remove {
		if len(settingsPath) > 0 {
			if _, err := c.MutateSettings(ctx, settingsNs, []SettingsPathOp{
				{Op: "unset", Path: settingsPath},
			}, nil); err != nil {
				return err
			}
		}
		if req.ClearAPIKey {
			_ = c.UnsetCredential(ctx, apiKeyEnv)
		}
		return nil
	}

	// Merge into existing user-configured profile (ns.User) rather than full schema defaults (ns.Value)
	// so DSH native advanced fields are preserved without dumping default schema fields into user config.
	profileVal := map[string]any{}
	if desc, dErr := c.DescribeSettings(ctx); dErr == nil {
		for _, ns := range desc.Namespaces {
			if ns.Ns != settingsNs || len(ns.User) == 0 {
				continue
			}
			var root map[string]any
			if json.Unmarshal(ns.User, &root) == nil {
				if existing := lookupNestedMap(root, settingsPath); existing != nil {
					for k, v := range existing {
						profileVal[k] = v
					}
				}
			}
		}
	}
	profileVal["apiKeyEnv"] = apiKeyEnv

	// Single-provider namespaces (e.g. llm-deepseek-api-key with empty settingsPath) do not accept
	// llm-pi-ai-specific displayName or api protocol fields.
	isPiAiDict := len(settingsPath) > 0
	if isPiAiDict {
		if v := strings.TrimSpace(req.DisplayName); v != "" {
			profileVal["displayName"] = v
		}
		if v := strings.TrimSpace(req.API); v != "" {
			profileVal["api"] = v
		}
	}
	if v := strings.TrimSpace(req.BaseURL); v != "" {
		profileVal["baseURL"] = v
	} else if isBuiltIn {
		delete(profileVal, "baseURL")
	}
	if len(req.Models) > 0 {
		if isPiAiDict {
			if _, hasOverrides := profileVal["modelOverrides"]; hasOverrides {
				return fmt.Errorf("%w: 供应商 %s 使用 modelOverrides 配置，暂不支持通过宠物改写 models", ErrInvalidInput, routeID)
			}
		}
		wireModels, mErr := buildWireModelEntries(req.Models, existingModelEntries(profileVal), isPiAiDict)
		if mErr != nil {
			return mErr
		}
		if len(wireModels) > 0 {
			profileVal["models"] = wireModels
		}
	} else if req.ClearModels && isBuiltIn {
		delete(profileVal, "models")
	}

	// Write credential only after the models payload validates so a rejected save leaves no credential side effect.
	if req.ClearAPIKey {
		if err := c.UnsetCredential(ctx, apiKeyEnv); err != nil {
			return err
		}
	} else if trimmedKey := strings.TrimSpace(req.APIKey); trimmedKey != "" {
		if err := c.SetCredential(ctx, apiKeyEnv, trimmedKey); err != nil {
			return err
		}
	}

	if len(settingsPath) > 0 {
		_, err := c.MutateSettings(ctx, settingsNs, []SettingsPathOp{
			{Op: "set", Path: settingsPath, Value: profileVal},
		}, nil)
		return err
	}
	if _, err = c.UpdateSettings(ctx, settingsNs, profileVal, nil); err != nil {
		return err
	}
	if req.ClearModels && isBuiltIn {
		if _, err = c.MutateSettings(ctx, settingsNs, []SettingsPathOp{
			{Op: "unset", Path: []string{"models"}},
		}, nil); err != nil {
			return err
		}
	}
	return nil
}

func lookupNestedMap(root map[string]any, path []string) map[string]any {
	cur := root
	for _, seg := range path {
		if cur == nil {
			return nil
		}
		next, ok := cur[seg].(map[string]any)
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func parseConfiguredModels(profile map[string]any) []protocol.DSHModelEntry {
	if profile == nil {
		return nil
	}
	rawList, ok := profile["models"].([]any)
	if !ok || len(rawList) == 0 {
		return nil
	}
	out := make([]protocol.DSHModelEntry, 0, len(rawList))
	for _, item := range rawList {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := stringField(obj, "id")
		if id == "" {
			continue
		}
		name := firstNonEmpty(stringField(obj, "name"), id)
		cw, _ := asFloat(obj["contextWindow"])
		mt, _ := asFloat(obj["maxTokens"])
		out = append(out, protocol.DSHModelEntry{
			ID:               id,
			Name:             name,
			ContextWindow:    int(cw),
			MaxTokens:        int(mt),
			ReasoningEfforts: parseReasoningEffortsConfig(obj),
		})
	}
	return out
}

func resolveDefaultAPIKeyEnv(cp ConfigurableProvider) string {
	if cp.NativeAuth != nil {
		for _, envName := range cp.NativeAuth.Env {
			trimmed := strings.TrimSpace(envName)
			if validCredRef(trimmed) {
				return trimmed
			}
		}
	}
	if cp.Provider == "deepseek-official" {
		return "DEEPSEEK_API_KEY"
	}
	return defaultAPIKeyEnv(cp.Provider)
}

func filterSupportedModalities(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, 2)
	for _, m := range raw {
		norm := strings.ToLower(strings.TrimSpace(m))
		if (norm == "text" || norm == "image") && !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

func defaultAPIKeyEnv(providerID string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(providerID)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	norm := strings.Trim(b.String(), "_")
	if norm == "" || (norm[0] >= '0' && norm[0] <= '9') {
		norm = "PROVIDER_" + norm
	}
	return norm + "_API_KEY"
}

func validCredRef(ref string) bool {
	if len(ref) == 0 {
		return false
	}
	for i, r := range ref {
		isLetter := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_'
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if i > 0 && !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

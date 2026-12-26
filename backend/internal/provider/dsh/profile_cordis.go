package dsh

import (
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// retiredManagedCordisIDs lists former plugin overlay blocks that must be stripped when
// syncing an existing companion profile's cordis.patch.yml after plugin pruning.
var retiredManagedCordisIDs = []string{
	"dsh-engram",
	"heartbeat",
}

type cordisPatchBlock struct {
	id  string
	raw string
}

func parseCordisPatchBlocks(doc string) []cordisPatchBlock {
	normalized := strings.ReplaceAll(doc, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	var blocks []cordisPatchBlock
	var cur []string
	flush := func() {
		if len(cur) == 0 {
			return
		}
		raw := strings.TrimRight(strings.Join(cur, "\n"), "\n")
		if strings.TrimSpace(raw) == "" {
			cur = nil
			return
		}
		blocks = append(blocks, cordisPatchBlock{
			id:  extractCordisBlockID(cur),
			raw: raw,
		})
		cur = nil
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "- ") || strings.TrimRight(line, " \t") == "-" {
			flush()
			cur = []string{line}
			continue
		}
		if len(cur) > 0 {
			cur = append(cur, line)
		}
	}
	flush()
	return blocks
}

func extractCordisBlockID(lines []string) string {
	// Determine the block's top-level mapping indentation from its first key line so nested keys
	// (e.g. `    id: chat` inside `  config:`) can never masquerade as the block's top-level id.
	topIndent := -1
	if len(lines) > 0 && strings.HasPrefix(lines[0], "-") {
		rest := strings.TrimPrefix(lines[0], "-")
		if trimmedRest := strings.TrimSpace(rest); trimmedRest != "" {
			topIndent = 1 + (len(rest) - len(strings.TrimLeft(rest, " ")))
			if after, ok := strings.CutPrefix(trimmedRest, "id:"); ok {
				if val := parseYAMLScalarToken(after); val != "" {
					return val
				}
			}
		}
	}
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		leadingSpaces := len(line) - len(strings.TrimLeft(line, " "))
		if leadingSpaces == 0 {
			continue
		}
		if topIndent < 0 {
			topIndent = leadingSpaces
		}
		if leadingSpaces != topIndent {
			continue
		}
		if after, ok := strings.CutPrefix(trimmed, "id:"); ok {
			if val := parseYAMLScalarToken(after); val != "" {
				return val
			}
		}
	}
	return ""
}

func parseYAMLScalarToken(raw string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if val[0] == '\'' || val[0] == '"' {
		quote := val[0]
		if end := strings.IndexByte(val[1:], quote); end >= 0 {
			return strings.TrimSpace(val[1 : 1+end])
		}
	}
	if idx := strings.Index(val, " #"); idx >= 0 {
		val = val[:idx]
	} else if idx := strings.Index(val, "\t#"); idx >= 0 {
		val = val[:idx]
	}
	return strings.TrimSpace(val)
}

func mergeCordisPatchYAML(desired, existing string) string {
	managedIDs := make(map[string]bool)
	for _, blk := range parseCordisPatchBlocks(desired) {
		if blk.id != "" {
			managedIDs[blk.id] = true
		}
	}
	// Always treat the full managed disabled-row universe (including browser UI rows toggled by enableWebUI)
	// as managed so switching Headless <-> Studio cleanly enables/disables browser UI entries instead of
	// preserving stale `disabled: true` rows as user-owned blocks.
	for _, id := range allManagedDisabledRowIDs() {
		managedIDs[id] = true
	}
	for _, id := range retiredManagedCordisIDs {
		managedIDs[id] = true
	}
	var preserved []string
	for _, blk := range parseCordisPatchBlocks(existing) {
		if blk.id != "" && managedIDs[blk.id] {
			continue
		}
		preserved = append(preserved, blk.raw)
	}
	if len(preserved) == 0 {
		return desired
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(desired, "\n"))
	b.WriteString("\n")
	for _, raw := range preserved {
		b.WriteString(raw)
		b.WriteString("\n")
	}
	return b.String()
}

// isBrowserUIRow reports whether a disabled-row id belongs to DSH's browser client (module loader, HMR,
// script realm and every `ui-*`/`client-ui-*` panel). `ui-deliverables`, `ui-cua` and `ui-open-in-app` are
// excluded because their host services stay disabled; `harness-dev-context` is a host-side system-prompt
// injector (not a browser UI module) that leaks SOURCE_ROOT and coding instructions, so it also stays off.
func isBrowserUIRow(id string) bool {
	switch id {
	case "ui-deliverables", "ui-cua", "ui-open-in-app":
		return false
	case "modules", "client-hmr", "script-realm", "script-realm-iframe", "cordis-client-runner",
		"api-remotes", "locale", "shortcuts":
		return true
	}
	return strings.HasPrefix(id, "ui-") || strings.HasPrefix(id, "client-ui-")
}

func withoutBrowserUIRows(rows []string) []string {
	kept := make([]string, 0, len(rows))
	for _, id := range rows {
		if !isBrowserUIRow(id) {
			kept = append(kept, id)
		}
	}
	return kept
}

// buildCompanionCordisPatchYAML produces the companion profile overlay:
//   - disables telemetry, host-facing tools (shell/files/CUA) and `ui-deliverables`/`ui-cua` in every mode;
//   - when enableWebUI is false (release / Headless): additionally disables the browser module loader, HMR,
//     script-realm and all `ui-*`/`client-ui-*` rows so no DSH web client is served;
//   - when enableWebUI is true (Studio layout): leaves that browser UI group enabled so the DSH web app and the
//     `./client` panels of the companion plugins can be embedded in Studio's DSH console;
//   - keeps `webserver`, `web-runtime` (openBrowser=false, printUrl=true), `connection`, `authentication-token`,
//     `settings-controller`, `session-controller`, `schedule`, and the 5 community plugins;
//   - switches `agent-preset-registry` default to `chat` and overrides `preset-chat` to a safe companion-only toolset (no bash/pwsh/fs/subagent/coding persona);
//   - locks `@kenz1117/dsh-engram` to `ingest: 'off'` and `hfEndpoint: 'https://hf-mirror.com'`.
func allManagedDisabledRowIDs() []string {
	return []string{
		// Browser client loader & HMR: blocks all third-party plugin ./client browser UI scripts.
		"modules",
		"client-hmr",
		"script-realm",
		"script-realm-iframe",
		"cordis-client-runner",
		"api-remotes",
		"harness-dev-context",
		// Telemetry & non-companion web features.
		"desktop-product-telemetry",
		"product-analytics",
		"session-telemetry-otel",
		"office-kit",
		"skill-office",
		"deepseek-chat-import",
		"message-feedback",
		"session-log-download",
		"open-in-app",
		"shared-texture",
		"directory-picker",
		"terminal-controller",
		"workspace-files",
		"device-hub",
		"remote-connection",
		"deliverable-file-references",
		"workspace-changes",
		"action-cards",
		"creation-recommendations",
		"plugin-recommendations",
		// All built-in web UI & CUA rows.
		"ui-file-actions",
		"ui-context-menu",
		"ui-open-in-app",
		"ui-settings-account",
		"ui-account-notifications",
		"ui-theme",
		"locale",
		"shortcuts",
		"ui-shortcuts",
		"ui-layout",
		"ui-responsive",
		"ui-react",
		"ui-slots",
		"ui-primitives",
		"ui-dockkit",
		"ui-renderer",
		"ui-session",
		"ui-session-status",
		"ui-sidebar",
		"ui-sidebar-right",
		"ui-sidebar-documentpreview",
		"ui-sidebar-browser",
		"ui-sidebar-terminal",
		"ui-sidebar-files",
		"ui-settings",
		"ui-settings-general",
		"ui-device-info",
		"ui-settings-models",
		"ui-plugin-manager",
		"ui-connector-account",
		"ui-conversation",
		"ui-approval",
		"ui-chat",
		"ui-brand-official",
		"ui-attachment",
		"ui-file-drag",
		"ui-tool",
		"ui-cordis",
		"ui-deliverables",
		"client-ui-action-cards",
		"client-ui-creation-recommendations",
		"client-ui-plugin-recommendations",
		"ui-workspace",
		"ui-directory-picker-browse",
		"ui-directory-picker-native",
		"ui-workflow-run",
		"ui-input-trigger",
		"ui-commands",
		"ui-skill",
		"ui-agent-team",
		"ui-subagent",
		"ui-reference",
		"ui-secret-mask",
		"ui-jobs",
		"ui-schedule",
		"ui-session-panel",
		"ui-goal",
		"ui-message-feedback",
		"ui-model-selection",
		"ui-permission",
		"ui-agent-preset",
		"ui-settings-session-log",
		"ui-settings-shell",
		"ui-settings-agent-loop",
		"ui-settings-subagent",
		"ui-settings-web-search",
		"ui-plan",
		"ui-user-questions",
		"ui-trajectory",
		"ui-cua",
		"cua-runtime",
	}
}

func buildCompanionCordisPatchYAML(enableWebUI bool) string {
	candidateDisabledRows := allManagedDisabledRowIDs()
	disabledRows := candidateDisabledRows
	if enableWebUI {
		disabledRows = withoutBrowserUIRows(candidateDisabledRows)
	}

	var b strings.Builder
	if enableWebUI {
		b.WriteString("# Auto-generated by muxiaokui-companion for the companion DSH profile (Studio layout: DSH web UI enabled).\n")
		b.WriteString("# Keeps local API/RPC/WebServer + 2 companion plugins (fish-memory, soul-md) + the DSH web client while disabling telemetry and host execution tools.\n\n")
	} else {
		b.WriteString("# Auto-generated by muxiaokui-companion for Headless companion DSH profile.\n")
		b.WriteString("# Keeps local API/RPC/WebServer + 2 companion plugins (fish-memory, soul-md) while disabling all web UI and host execution tools.\n\n")
	}

	b.WriteString("- id: web-runtime\n")
	b.WriteString("  config:\n")
	b.WriteString("    openBrowser: false\n")
	b.WriteString("    surfaceContext: false\n")
	b.WriteString("    printUrl: true\n\n")

	// Switch default preset to the native `chat` preset and replace its plugin list with a clean,
	// host-safe companion set (no coding persona prefix, no bash/pwsh/fs/subagent tools, no tool allowlist
	// that would block fish-memory / soul-md / feiyu-mood tools).
	b.WriteString("- id: agent-preset-registry\n")
	b.WriteString("  config:\n")
	b.WriteString("    default: chat\n\n")

	b.WriteString("- id: preset-chat\n")
	b.WriteString("  config:\n")
	b.WriteString("    id: chat\n")
	b.WriteString("    order: 0\n")
	b.WriteString("    plugins:\n")
	b.WriteString("      - id: optional-working-directory-context\n")
	b.WriteString("        name: '@deepseek-ai/dsh-working-directory-context'\n")
	b.WriteString("        config:\n")
	b.WriteString("          required: false\n")
	b.WriteString("      - id: latest-reminder\n")
	b.WriteString("        name: '@deepseek-ai/dsh-latest-reminder'\n")
	b.WriteString("      - id: compaction\n")
	b.WriteString("        name: cordis:group\n")
	b.WriteString("        group: true\n")
	b.WriteString("        isolate:\n")
	b.WriteString("          compaction: true\n")
	b.WriteString("        config:\n")
	b.WriteString("          - id: compaction-basic\n")
	b.WriteString("            name: '@deepseek-ai/dsh-compaction-basic'\n")
	b.WriteString("            config:\n")
	b.WriteString("              modelPolicies:\n")
	for _, localModelID := range []string{
		protocol.DefaultLLMModel4BID,
		protocol.DefaultLLMModel9BID,
		protocol.DefaultLLMModelQwen4ID,
	} {
		b.WriteString("                - provider: ")
		b.WriteString(protocol.DSHLocalProviderID)
		b.WriteString("\n")
		b.WriteString("                  model: ")
		b.WriteString(localModelID)
		b.WriteString("\n")
		b.WriteString("                  thresholdRatio: 0.8\n")
		b.WriteString("                  headroomTokens: 4096\n")
		b.WriteString("                  retainRatio: 0.2\n")
		b.WriteString("                  maxTokens: 2048\n")
	}
	b.WriteString("          - id: command-compact\n")
	b.WriteString("            name: '@deepseek-ai/dsh-command-compact'\n\n")

	for _, id := range disabledRows {
		b.WriteString("- id: ")
		b.WriteString(id)
		b.WriteString("\n  disabled: true\n")
	}

	return b.String()
}

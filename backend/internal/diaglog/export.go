package diaglog

import (
	"fmt"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

// ExportText generates a sanitized plain-text troubleshooting report containing optional
// environment/hardware metrics, VRAM process rankings, log source metadata, and up to 1000 matching logs.
func (s *Service) ExportText(opts QueryOptions, metrics *protocol.SystemMetricsSnapshot, env *protocol.EnvReport) (string, error) {
	queryOpts := opts
	if queryOpts.Limit <= 0 || queryOpts.Limit > maxQueryLimit {
		queryOpts.Limit = maxQueryLimit
	}
	resp, err := s.Query(queryOpts)
	if err != nil {
		return "", err
	}

	sourceLabel := strings.TrimSpace(queryOpts.Source)
	if sourceLabel == "" {
		sourceLabel = "all"
	}
	levelLabel := strings.TrimSpace(queryOpts.Level)
	if levelLabel == "" {
		levelLabel = "all"
	}

	var b strings.Builder
	writeLine := func(line string) {
		b.WriteString(SanitizeLine(line))
		b.WriteByte('\n')
	}

	writeLine("=== AI 桌宠 运行排障报告 ===")
	writeLine(fmt.Sprintf("导出时间: %s", time.Now().Format(rfc3339MillisLayout)))
	writeLine(fmt.Sprintf("日志目录: %s", resp.LogsDir))
	writeLine(fmt.Sprintf("筛选条件: source=%s level=%s query=%q limit=%d (匹配 %d 条，导出 %d 条，截断=%v)",
		sourceLabel, levelLabel, strings.TrimSpace(queryOpts.Query), queryOpts.Limit, resp.TotalMatched, len(resp.Entries), resp.Truncated))
	b.WriteByte('\n')

	if env != nil {
		writeLine("--- 环境与硬件摘要 ---")
		writeLine(fmt.Sprintf("系统: %s/%s | CPU: %s (%d 核) | 内存: %.1f GB",
			env.OS, env.Arch, env.CPUName, env.CPUCores, env.RAMGB))
		if env.PrimaryGPU != nil {
			writeLine(fmt.Sprintf("主显卡: %s (%s, %.1f GB, 驱动 %s)",
				env.PrimaryGPU.Name, env.PrimaryGPU.Vendor, env.PrimaryGPU.VRAMGB, env.PrimaryGPU.DriverVersion))
		} else if len(env.GPUs) > 0 {
			for _, g := range env.GPUs {
				writeLine(fmt.Sprintf("显卡: %s (%s, %.1f GB, 驱动 %s)",
					g.Name, g.Vendor, g.VRAMGB, g.DriverVersion))
			}
		}
		if len(env.Runtimes) > 0 {
			parts := make([]string, 0, len(env.Runtimes))
			for _, rt := range env.Runtimes {
				state := "missing"
				if rt.Ready {
					state = "ready"
				} else if rt.Corrupted {
					state = "corrupted"
				}
				parts = append(parts, fmt.Sprintf("%s=%s(%s)", rt.ID, state, rt.Version))
			}
			writeLine("运行时组件: " + strings.Join(parts, ", "))
		}
		if len(env.Warnings) > 0 {
			for _, w := range env.Warnings {
				writeLine("环境告警: " + w)
			}
		}
		b.WriteByte('\n')
	}

	if metrics != nil {
		writeLine("--- 实时资源与显存摘要 ---")
		writeLine(fmt.Sprintf("CPU: %.1f%% | RAM: %.2f / %.2f GB (%.1f%%)",
			metrics.CPUPercent, metrics.RAMUsedGB, metrics.RAMTotalGB, metrics.RAMPercent))
		if metrics.VRAMAvailable {
			writeLine(fmt.Sprintf("GPU: %s | VRAM: %.2f / %.2f GB (%.1f%%)",
				metrics.GPUName, metrics.VRAMUsedGB, metrics.VRAMTotalGB, metrics.VRAMPercent))
		} else if metrics.GPUName != "" {
			writeLine(fmt.Sprintf("GPU: %s | VRAM: 不可用", metrics.GPUName))
		}
		writeLine(fmt.Sprintf("AI 桌宠合计占用: 内存 %.1f MB | 显存 %.1f MB",
			metrics.AppTotalMB, metrics.AppTotalVRAMMB))
		if len(metrics.Modules) > 0 {
			writeLine("模块占用明细:")
			for _, m := range metrics.Modules {
				writeLine(fmt.Sprintf("  - %s (%s) [%s]: RAM %.1f MB | VRAM %.1f MB",
					m.Label, m.ID, m.State, m.MemoryMB, m.VRAMMB))
			}
		}
		if len(metrics.VRAMProcesses) > 0 {
			writeLine("全机显存进程排行:")
			for i, proc := range metrics.VRAMProcesses {
				tag := "外部进程"
				if proc.IsCompanion {
					if proc.ModuleLabel != "" {
						tag = "AI 桌宠/" + proc.ModuleLabel
					} else {
						tag = "AI 桌宠"
					}
				}
				writeLine(fmt.Sprintf("  %d. PID=%d %s [%s]: %.1f MB",
					i+1, proc.PID, proc.Name, tag, proc.VRAMMB))
			}
		}
		b.WriteByte('\n')
	}

	writeLine("--- 日志文件状态 ---")
	for _, src := range resp.Sources {
		if !src.Exists {
			writeLine(fmt.Sprintf("  - %s (%s / %s): 不存在", src.Label, src.ID, src.Filename))
			continue
		}
		updated := time.UnixMilli(src.UpdatedMS).In(time.Local).Format(rfc3339MillisLayout)
		writeLine(fmt.Sprintf("  - %s (%s / %s): %d bytes, 更新于 %s",
			src.Label, src.ID, src.Filename, src.SizeBytes, updated))
	}
	b.WriteByte('\n')

	writeLine(fmt.Sprintf("--- 匹配日志 (%d 条) ---", len(resp.Entries)))
	if len(resp.Entries) == 0 {
		writeLine("(无匹配日志)")
	} else {
		for _, e := range resp.Entries {
			ts := e.Timestamp
			if ts == "" {
				ts = "-"
			}
			lvl := strings.ToUpper(e.Level)
			if lvl == "" {
				lvl = "INFO"
			}
			if e.Module != "" {
				writeLine(fmt.Sprintf("%s [%s] [%s] [%s] %s", ts, e.Source, lvl, e.Module, e.Message))
			} else {
				writeLine(fmt.Sprintf("%s [%s] [%s] %s", ts, e.Source, lvl, e.Message))
			}
		}
	}

	return b.String(), nil
}

# AGENTS.md — 本仓库 AI 协同开发与门禁规则

本仓库内嵌了开源结构化开发方法论 [godkey-skill](https://github.com/godkey1314/godkey-skill)（`.skill/godkey-skill/`）与跨语言确定性门禁脚本，任何通过 AI 编码助手（Antigravity、Claude Code、Codex、Cursor、OpenCode 等）参与本仓库工程开发或正式代码审查的会话都必须遵守以下规则。

## 1. 触发边界（白名单）

- **必须触发**：明确的新功能开发、Bug 修复、代码重构、架构调整、模块添加、正式代码审查。
- **不触发**：纯只读问答、代码讲解、资料理解、纯文案错别字微调或未要求落盘改动的方案讨论。

## 2. 工程任务强制流程

动手修改第一行源码前，必须依次执行：

1. **先读技能与规范**：通读 `.skill/godkey-skill/SKILL.md` 与 `doc/06-开发规范/代码规范.md`（切勿凭经验硬写或照抄历史破窗）。
2. **前置审计**：在仓库根目录执行：
   ```bash
   python .skill/godkey-skill/scripts/godkey_gate.py audit --project-root .
   ```
   （首次在本机启用动态功能包时，若 `doc/09-迭代变更/` 尚未创建，可先建本地目录或按需执行 `init`；日常开发完成后需同步更新受影响的 `doc/01~07` 文档。）
3. **按子流程推进**：通读 `.skill/godkey-skill/references/` 中对应子流程（开发 / 审查 / 测试 / 文档与变更体系），先读文档与上下游源码，严禁伪拆分、测试作弊、压制类型/Lint 检查或硬凑特例补丁。

## 3. 必过质量门禁（不可绕过）

门禁配置唯一真相源为 `doc/.godkey.json`，所有改动提交前均须通过：

```bash
# Go 后端静态检查与全量单测
go -C backend vet ./...
go -C backend test -count=1 ./...

# 前端类型检查、Biome 静态检查与全量单测
pnpm --dir frontend typecheck
pnpm --dir frontend check
pnpm --dir frontend test

# 单文件 500 行上限、6 项跨语言架构卫生红线与门禁脚本自测
node scripts/check-file-lines.mjs
node scripts/check-arch-hygiene.mjs
node --test scripts/check-file-lines.test.mjs scripts/check-arch-hygiene.test.mjs
```

核心架构红线（由 `scripts/check-arch-hygiene.mjs` 与 `scripts/check-file-lines.mjs` 机械拦截）：
- 业务源码单文件硬上限 **500 行**（零基线豁免）；
- 前端零运行时循环依赖、零 `any`、零 `@ts-ignore` / `@ts-expect-error` / `biome-ignore`；
- `frontend/apps/player/` 与 `frontend/apps/studio/` 物理隔离（Player 严禁引用 Studio 或 `StudioApiClient`）；
- Go 后端 16 个包单向依赖边界（`transport` 禁直连 `store`/`provider`，公共基础层零业务依赖），业务代码禁 `fmt.Print*`；
- 禁止按临时波次/工单命名测试文件。

## 4. 引擎级硬守卫与本地 Git Hook

- 仓库已内置可移植引擎级硬守卫配置（直接指向 `.skill/godkey-skill/scripts/godkey_gate.py`，克隆即生效）：
  - Antigravity：`.agents/skills.json` + `.agents/hooks.json`
  - Claude Code：`.claude/settings.json`
- 克隆仓库后建议额外安装本地 Git `pre-commit` 门禁（对所有 AI 工具与人工提交统一生效）：
  ```bash
  python .skill/godkey-skill/scripts/godkey_gate.py install-hook --project-root .
  ```
- **严禁** AI 擅自修改、禁用或绕过 `doc/.godkey.json`、`.agents/hooks.json`、`.claude/settings.json`、`.skill/godkey-skill/` 与 `.git/hooks/*`。


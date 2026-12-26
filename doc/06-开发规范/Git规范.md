# Git 协作规范

> 定义本项目的分支约定、提交信息格式与提交前质量检查要求。

## 1. 分支与版本约定

- `main`：稳定主干分支，保持随时可编译、可测试状态；正式发版使用语义化标签（如 `v0.2.0`）。
- `feat/<功能名>`：新功能或模块扩展分支。
- `fix/<问题名>`：缺陷修复分支。

## 2. Commit Message 格式

```text
<type>(<scope>): <subject>

<可选正文：说明动机与关键改动>
```

| Type | 说明 |
|------|------|
| `feat` | 新功能 |
| `fix` | Bug 修复 |
| `docs` | 文档更新 |
| `refactor` | 重构（不改变外部行为） |
| `test` | 测试新增或调整 |
| `perf` | 性能优化 |
| `chore` | 构建、依赖、脚本与工具维护 |

## 3. 提交前质量与安全红线

- 禁止提交 `.env`、私钥、令牌、账密、本地数据库（`data/*.db`）、模型权重（`models/`）或私有角色资产（`live2d/`、`packs/local-*`、`defaults/*.zip`）；仓库仅保留 `.env.example`。
- 禁止对公共主干分支执行 `git push --force` 或 `git reset --hard`。
- 禁止遗留调试日志（`fmt.Print*`、`console.log`）、裸 `any` 或类型/Lint 压制注释。
- 提交前应确保以下检查全部通过：
  - `go -C backend vet ./...` 与 `go -C backend test -count=1 ./...`
  - `pnpm --dir frontend typecheck`、`check`、`test` 与 `build`
  - `node scripts/check-file-lines.mjs` 与 `node scripts/check-arch-hygiene.mjs`

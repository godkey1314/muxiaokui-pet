# 沐小葵桌宠（`muxiaokui-pet`）

> 作者：神钥 · **免费开放源码，严禁任何形式商用与倒卖**（详见 [LICENSE](LICENSE)）

面向 Windows 的本地优先（Local-First）透明无边框 Live2D 桌宠与零代码可配置交互工坊，支持**默认秒开纯桌宠、按需开启 AI 对话 / 本地语音播报 / 全双工语音通话**，并可在本地推理（NVIDIA CUDA / AMD ROCm / Vulkan `llama.cpp` / CPU 回落）与第三方 OpenAI 兼容 API 之间无缝切换。

## 演示与展示

> 即将补充沐小葵桌宠实机演示视频与互动截图（可在 GitHub 网页编辑器中直接拖入录屏视频生成在线播放器，不占用仓库代码体积）。

<!--
### 实机演示视频
（将录好的 .mp4 演示视频拖入此处）

### 界面预览
| 透明桌面陪伴端（Player） | 零代码创作工坊（Studio） |
|---|---|
| （待补充截图） | （待补充截图） |
-->

## 核心特性

- **双原生 Windows 桌面壳（零 CGO Edge WebView2）**：单后端租约式生命周期（同一目录仅运行 1 个 `muxiaokui-server.exe`），同时提供透明点击穿透桌宠端（`沐小葵桌宠.exe`）与创作者管理后台（`沐小葵桌宠后台.exe`）。
- **渐进式按需增强**：默认关闭重型 AI 与语音链路以零显存占用秒开桌宠；按需开启「AI 对话」「对话语音播报」「语音通话」三个独立开关。
- **DSH 原生大脑唯一真相源**：对话模型目录、凭据、会话记忆与插件配置全面复用 `@deepseek-ai/dsh`，后端不重造 LLM 客户端或平行聊天历史表。
- **物理隔离的本地语音感官 Sidecar**：支持按角色拆分的 Python 3.12 虚拟环境（`.runtime/voice-venvs/.venv-stt` 轻量 CPU `SenseVoice + Smart Turn v3.2`；`.venv-tts` GPU/CPU `Qwen3-TTS` 零样本克隆与 `custom_voice` 微调模型），支持流式 PCM16 输出、协作打断与实时口型同步。
- **零代码可视化创作与小游戏沙盒**：在 Studio 后台可视化管理 Live2D 模型构图与标签、按角色隔离的物品/演出/四段交互规则、角色语音包以及独立沙盒小游戏，支持标准 ZIP 资产包差异预览与增量/覆盖导入导出。
- **原地无损更新与自动回滚**：支持内置主/备双默认更新源自动回落、Ed25519 数字签名校验、本地 `.mkupdate`/`.zip` 更新包无损导入、更新前 SQLite 热备与新版自检失败自动回滚，完整保留全部聊天记忆、模型、角色包与语音环境。

## 仓库结构

```text
muxiaokui-pet/
├── backend/                # Go 1.26 主控后端（cmd/{server,desktop,studio} 与 internal/*）
├── frontend/
│   ├── apps/player/        # 对外透明无边框 Live2D 桌宠端（物理隔离，零 Studio 引用）
│   ├── apps/studio/        # 创作者与语音管理后台（/studio/）
│   └── packages/shared/    # 前后端共享协议类型、Live2D/音频/小游戏/更新无头纯 TS 引擎
├── sidecars/voice/         # 本地语音 Sidecar（server.py 薄入口 + voice_sidecar/ 模块化子包）
├── scripts/                # Windows 桌面打包、一键安装脚本（Inno Setup）、发布拆包与质量门禁脚本
├── .github/workflows/      # 推标签自动构建、验签并发布 GitHub Release（Setup.exe + 便携包 + 增量更新包）
├── CHANGELOG.md            # 版本更新日志（发版自动提取写入 Release 与 latest.json）
├── doc/                    # 产品介绍、使用指南、架构、功能设计、数据库、开发规范与部署文档（见 doc/README.md）
├── .skill/godkey-skill/    # 内置 AI 结构化开发方法论与跨平台门禁脚本（配套 AGENTS.md / CLAUDE.md 与多宿主 Hook）
└── LICENSE                 # 非商业用途许可协议（禁止商用）
```

## 环境依赖

| 依赖 | 建议版本 | 用途 |
|---|---|---|
| Go | `1.26+` | 编译后端与零 CGO Windows 桌面壳（必填） |
| Node.js / pnpm | `Node >= 24.22.3` / `pnpm` | 前端构建测试与 DSH 运行时 |
| Python + `uv` | `Python 3.12` + `uv 0.10+` | 可选，仅本地语音 Sidecar 开发/测试需要（纯 API 模式不需要） |
| FFmpeg | `6.0+` | 可选，语音与媒体素材标准化（运行期支持便携自动引导） |

## 本地开发与验证

```powershell
# 1. 初始化本地环境变量（.env 已忽略，切勿提交密钥）
Copy-Item .env.example .env

# 2. 安装前端依赖
pnpm --dir frontend install

# 3. 启动开发态后端（默认仅监听 127.0.0.1:18080）与双端前端
go -C backend run ./cmd/server --standalone
pnpm --dir frontend dev:player   # 玩家端 :5173
pnpm --dir frontend dev:studio   # 管理后台 :5174
```

> 说明：开源源码仓库**不内置人物模型、语音包与私有素材**（`live2d/`、`packs/`、`models/`、`defaults/*.zip` 均默认留空）。首次启动后可在 Studio 管理后台「Live2D 形象」直接导入任意 Cubism 4 `.zip` 模型或标准角色资产包，或将导出的角色母包放入 `defaults/default-bundle.zip` 实现冷启自动初始化。

### 全仓质量检查与测试

```powershell
# Go 后端静态检查与全量测试
go -C backend vet ./...
go -C backend test -count=1 ./...

# 前端类型检查、Biome Lint、单元测试与生产构建
pnpm --dir frontend typecheck
pnpm --dir frontend check
pnpm --dir frontend test
pnpm --dir frontend build

# 跨语言单文件 500 行上限、架构卫生与脚本自测
node scripts/check-file-lines.mjs
node scripts/check-arch-hygiene.mjs
node --test scripts/check-file-lines.test.mjs scripts/check-arch-hygiene.test.mjs

# （推荐）安装本地 Git pre-commit 门禁
python .skill/godkey-skill/scripts/godkey_gate.py install-hook --project-root .
```

> AI 协同开发说明：本仓库内置的工程规范与硬守卫体系基于开源项目 [godkey-skill](https://github.com/godkey1314/godkey-skill)（https://github.com/godkey1314/godkey-skill），仓内已预置 [AGENTS.md](AGENTS.md)、[CLAUDE.md](CLAUDE.md)、[.skill/godkey-skill/SKILL.md](.skill/godkey-skill/SKILL.md)、[doc/.godkey.json](doc/.godkey.json) 以及 Antigravity / Claude Code 的可移植硬守卫配置（`.agents/`、`.claude/`）。

## Windows 一键打包与实机自检

```powershell
# 编译前端 + Go 零 CGO 三端二进制，并执行双端 --check-runtime 实机自检
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-desktop.ps1

# 组装纯净无内置角色版绿色发行包 dist\studio-app\（若已放置 defaults\default-bundle.zip 则自动打入母包）
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-desktop.ps1 -Bundle -AllowEmptySeed -Version 0.1.0

# 自动发版：先在 CHANGELOG.md 顶部新增 `## vX.Y.Z` 章节并提交，再推送版本标签即可触发 GitHub Actions
# 自动打出 Setup.exe + 绿色便携包 + Ed25519 签名在线更新包（需在仓库 Secrets 配置 MUXIAOKUI_UPDATE_PRIVKEY）
git tag v0.1.0 && git push origin v0.1.0
```

## 开源许可、隐私与资产边界

- **禁止商用**：本项目源代码采用非商业用途开放源码许可（见 [LICENSE](LICENSE)），欢迎个人免费学习、使用与非盈利二创，**严禁任何形式的商业售卖、打包倒卖与收费服务**。
- **资产隔离**：仓库不含人物模型（`live2d/*`）、用户数据库（`data/*.db`）、环境变量（`.env`）、模型权重（`models/*`）、私有角色包/动作/小游戏（`packs/local-*`、`pet-assets/`、`minigames/local-*`）、隔离运行目录（`.runtime/`、`.dsh-home/`）与出厂母包（`defaults/*.zip`）。
- **第三方声明**：前端静态包含的 `live2dcubismcore.min.js` 版权归 Live2D Inc. 所有，使用与再分发须遵守 Live2D 官方 SDK 许可条款；同人展示形象之原始版权归原版权方与权利人所有。
- 完整架构设计、功能蓝图与部署运维手册请参阅 [doc/README.md](doc/README.md)。

欢迎加入QQ群分享交流，提供完整沐小葵模型包以及语音包，因体积过大不便直接在git分享：
<img height="400" alt="QQ 交流群二维码" src="https://github.com/user-attachments/assets/195f7d4d-f395-4a25-8e8b-3e57893301c2" />


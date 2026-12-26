package minigame

const templateReadmeText = `桌宠 · 小游戏接入协议 v1 空白模板
============================================

1. 标准目录结构与命名规范
- game.json         必需：小游戏清单（L1 元信息/画框/自由自定义事件 + L2 可选换肤素材与文案）
- index.html        必需：小游戏入口页面（支持 Canvas 2D / 纯 JS / Phaser / PixiJS 等静态前端）
- assets/           推荐：图片/音频等静态资源目录（示例 assets/mascot.png）
- js/ 、css/        可选：拆分脚本与样式目录
- pet-game-sdk.js   离线本地预览副本；导入桌宠后宿主会自动从 /minigames/sdk/pet-game-sdk.js 提供最新版
- 命名约束：包内所有目录与文件名仅允许小写英文字母 a-z、数字 0-9、点 .、短横线 -、下划线 _（禁止中文、空格、大写字母及 .svg/.wasm）
- 画框上限：竖屏（portrait）宽 240~460 × 高 320~600 且高 >= 宽；横屏（landscape）宽 360~640 × 高 220~420 且宽 >= 高

2. 自定义事件规范（无固定事件表，按玩法自由声明）
- 在 game.json 的 events[] 中按玩法自由定义 3~8 个事件（也支持 events: [] 纯休闲无事件游戏）：
  { "key": "catch_fish", "label": "钓到好鱼" }
- key 仅限小写字母/数字/./-/_；priority 省略时默认为 1（常规 P1，受全局防刷屏保护），仅关键时刻显式标 priority: 0（紧急 P0，可插队）。
- 后续增删事件或改代码后，直接重新导入同名 .zip 并选择「覆盖更新」，将自动保留自定义图标、换肤与仍匹配的绑定！

3. 核心 API（window.PetGame）
- PetGame.ready()                         页面加载完成后通知桌宠宿主下发配置
- PetGame.emit(eventKey, payload)         上报 game.json 中声明的自定义事件（如 PetGame.emit("catch_fish", { score: 200 })）
- PetGame.reportScore(score, meta)        上报本局分数，自动记录最高分并在破纪录时反馈
- PetGame.getAsset(key)                   获取 L2 可替换图片槽位当前生效 URL（自动支持玩家自定义换肤）
- PetGame.getText(key, fallback)          获取 L2 可替换文案槽位当前生效文案
- PetGame.onInit(fn)                      监听宿主初始化与换肤热更新
- PetGame.onControl(fn)                   监听宿主控制指令（pause / resume / restart / set_muted / reload_overrides / sync_score）
- PetGame.getState(key)                   读取本游戏存档中某个键的值（请在 onInit 之后调用；无存档返回 null）
- PetGame.saveState(key, value)           保存一个键（value 为任意可 JSON 序列化数据；传 null 删除该键；按游戏隔离并跨会话保留）
- 存档说明：存档键名 1~64 位字母/数字/./-/_，单值 ≤ 256 KiB（262144 字节），每游戏最多 32 个键、总量 ≤ 1 MiB（1048576 字节）；onInit 回调参数 cfg.state 为整份已存数据 { key: value }；宿主沙盒内 localStorage 不可用，跨会话保存数据请只用上述存档 API。

4. 安全沙盒约束
- 游戏运行于 <iframe sandbox="allow-scripts"> 且禁用外部网络请求（connect-src 'none'），请将全部静态资源打入 zip 内。
- 打包后直接导入 Studio「小游戏」管理台即可自动读取全部自定义事件并实时试玩！
`

/**
 * Author-facing prompt describing the "桌宠小游戏接入协议 v1" for AI-generated minigames.
 * Kept in its own module so `minigame.ts` stays under the line ratchet; re-exported from there.
 */
export const MINIGAME_AI_CREATION_PROMPT = `请帮我制作一个兼容「桌宠小游戏接入协议 v1」的纯静态 HTML5 小游戏，并整理为可直接压缩成 .zip 导入的文件列表：

【1. 标准目录结构与命名规范（导入体检 1:1 校验）】
- 根目录必须包含 game.json 和 index.html
- 推荐子目录：assets/（图片/音频）、js/（脚本）、css/（样式）；可选附带 readme.txt
- 文件与目录命名：所有路径仅允许小写英文字母 a-z、数字 0-9、点 .、短横线 -、下划线 _（严禁中文、空格、大写字母、以点开头的隐藏文件及 Windows 保留名）
- 仅允许静态白名单后缀：.html / .js / .mjs / .css / .json / .png / .webp / .jpg / .jpeg / .gif / .wav / .mp3 / .ogg / .woff2（严禁 .svg 与 .wasm）
- 运行在 <iframe sandbox="allow-scripts"> 且禁用外部网络（connect-src 'none'），严禁引用外网 CDN、严禁调用 fetch 访问后端 API，所有脚本/样式/图片必须打包在 zip 内。
- 桌宠沙盒内 localStorage / sessionStorage / IndexedDB 均不可用（访问会抛错），需要跨会话保存的数据请只用第 5 节的 PetGame 存档 API。

【2. 固定画框尺寸边界（务必按游戏类型二选一）】
- 竖屏游戏（"orientation": "portrait"，桌宠端自动向左/向右扩窗，停靠在角色身旁）：
  · baseWidth 须在 240~460 之间，baseHeight 须在 320~600 之间，且 baseHeight >= baseWidth（推荐 360×560）
- 横屏游戏（"orientation": "landscape"，桌宠端自动向上/向下扩窗，停靠在角色上方或下方）：
  · baseWidth 须在 360~640 之间，baseHeight 须在 220~420 之间，且 baseWidth >= baseHeight（推荐 600×360）
- 请让游戏画面自适应 100% 占满 iframe 画布（禁止出现滚动条），宿主将按你声明的固定宽高 1:1 稳定渲染（仅物理屏幕放不下时等比缩小）。

【3. 自由自定义陪玩事件（无固定事件表，按玩法自由设计）】
- 你无需套用固定事件名！请根据本游戏真实玩法，在 game.json 的 events[] 中自由声明 3~8 个贴合玩法的事件（若是无需陪玩联动的纯休闲游戏，也可以写 "events": []）：
  · 每个事件只需填写 "key"（1~64 位小写字母/数字/./-/_，如 "catch_goldfish" / "merge_watermelon" / "puzzle_solved"）和 "label"（中文显示名，如 "钓到金鱼" / "合成大西瓜" / "解开谜题"）。
  · "priority" 可省略（默认 1 = 常规 P1，受全局防刷屏保护）；仅对极少数关键高潮或危机节点显式写 "priority": 0（紧急 P0，允许插队提醒）；高频琐碎事件可写 "priority": 2（低优 P2）。
- Studio 导入 .zip 后会自动读取 events[] 的 key 与 label 生成可视化绑定列表，玩家可逐项自由绑定不同语音、表情、动作、演出或交互规则；后续修改玩法增删事件后，直接重新导入同名 .zip 并选择「覆盖更新」即可保留原有绑定与自定义换肤/图标。

【4. game.json 协议 v1 示例】
{
  "protocolVersion": 1,
  "id": "local-my-game",
  "name": "游戏中文名",
  "version": "1.0.0",
  "entry": "index.html",
  "cover": "assets/cover.png",
  "description": "一句话简介",
  "controls": ["方向键 / 鼠标操作", "空格触发技能"],
  "frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
  "events": [
    { "key": "round_start", "label": "开局加油" },
    { "key": "catch_goldfish", "label": "钓到金鱼", "defaultCooldownMs": 4000 },
    { "key": "line_snap", "label": "鱼线快断了", "priority": 0, "defaultCooldownMs": 5000 },
    { "key": "new_record", "label": "刷新最高分", "priority": 0, "defaultCooldownMs": 8000 },
    { "key": "round_finish", "label": "本局结算" }
  ],
  "assets": [
    { "key": "player", "label": "主角贴图", "default": "assets/player.png", "recommendedSize": "128×128 PNG 透明底" }
  ],
  "texts": [
    { "key": "title", "label": "游戏标题", "default": "我的小游戏", "maxRunes": 24 }
  ]
}
（横屏游戏请将 frame 设为如 { "orientation": "landscape", "baseWidth": 600, "baseHeight": 360 }；assets 与 texts 为 L2 可选换肤与改文案能力，不需要可省略。）

【5. 页面接入 SDK（window.PetGame）】
在 index.html 中引入 <script src="/minigames/sdk/pet-game-sdk.js"></script>，并使用以下 6 组核心 API：
1. PetGame.ready() — 页面初始化完成时调用，触发宿主下发高分、静音态、换肤素材与已存存档。
2. PetGame.emit(eventKey, payload) — 在关键玩法节点上报你在 game.json 中声明的自定义事件 key（如 PetGame.emit("catch_goldfish", { score })）。
3. PetGame.reportScore(score, meta) — 结束或破纪录时上报分数。
4. PetGame.getAsset(key) / PetGame.getText(key, fallback) — 获取玩家在后台替换的贴图 URL 与文案（图片加载失败时自动回退到默认绘制）。
5. PetGame.onInit(cfg => ...) 与 PetGame.onControl(msg => ...) — 响应宿主 restart / pause / resume / set_muted / reload_overrides / sync_score 指令；onInit 回调参数 cfg.state 是宿主下发的整份已存存档对象 { key: value }。
6. 跨会话存档（进度、设置、关卡、图鉴、最高纪录等任何需要保留的数据，按游戏自动隔离）：
   · PetGame.getState(key) — 读取一个存档键的值，没有存档时返回 null；返回的是副本，直接修改它不会被保存。
   · PetGame.saveState(key, value) — 保存一个存档键：value 为任意可 JSON 序列化的数据（对象/数组/字符串/数字/布尔）；传 null 表示删除该键。
   · 键名规则：1~64 位字母、数字、点 .、短横线 -、下划线 _；单个值序列化后 ≤ 256 KiB（262144 字节）；每个游戏最多 32 个键、存档总量 ≤ 1 MiB（1048576 字节）。
   · 调用时机：PetGame.ready() 之后读取才保证拿到宿主已存数据（在 onInit 回调内或之后读写最稳妥）；saveState 调用后立即在本页生效，并由宿主异步落盘，关掉游戏、重开桌宠后依然存在。
   · 独立浏览器预览（未连接桌宠宿主）时 window.PetGame 不存在，调用前先判断 typeof window.PetGame !== "undefined"，缺失时游戏照常运行、只是不保存存档（不要把 localStorage 当作后备方案，桌宠沙盒里它会抛错）。

【我想做的游戏玩法】
（请在这里补充你想做的游戏主题、核心操作与希望桌宠在哪些节点互动，例如：竖屏钓鱼 / 合成大西瓜 / 像素解谜 / 横屏跑酷……）`;

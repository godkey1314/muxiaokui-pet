package minigame

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"

	"muxiaokui-companion/internal/protocol"
)

// BuildTemplateZip generates a clean, runnable protocol v1 blank template zip that passes ImportZip directly.
func BuildTemplateZip() ([]byte, error) {
	manifest := protocol.MinigameManifest{
		ProtocolVersion: ProtocolVersionV1,
		ID:              "local-my-minigame",
		Name:            "我的小游戏模板",
		Version:         "1.0.0",
		Entry:           "index.html",
		Cover:           "assets/mascot.png",
		Description:     "桌宠小游戏协议 v1 空白接入模板，示范自由自定义事件 key + 中文名称上报与 L2 贴图/文案替换。",
		Author:          "Creator",
		Controls: []string{
			"点击页面按钮测试自定义事件触发与分数上报",
			"在 Studio 右侧为每个自定义事件绑定桌宠语音/动作并替换贴图或文案",
		},
		Frame: protocol.MinigameFrameSpec{
			Orientation: "portrait",
			BaseWidth:   360,
			BaseHeight:  560,
		},
		Events: []protocol.MinigameEventSpec{
			{Key: "round_start", Label: "开局加油", Description: "开始新一局游戏时触发", Priority: 1, DefaultCooldownMS: 3000},
			{Key: "catch_fish", Label: "钓到好鱼", Description: "触发关键玩法收获时上报（示例自定义事件）", Priority: 1, DefaultCooldownMS: 4000, PayloadHint: "{ score: 200 }"},
			{Key: "lucky_combo", Label: "连击暴击", Description: "连续成功或打出高倍率时触发", Priority: 2, DefaultCooldownMS: 4500, PayloadHint: "{ combo: 5 }"},
			{Key: "crisis_alert", Label: "紧急状况", Description: "生命危急或快超时时触发紧急提醒（显式 P0 允许插队）", Priority: 0, DefaultCooldownMS: 5000, PayloadHint: "{ hp: 1 }"},
			{Key: "new_record", Label: "刷新纪录", Description: "超越历史最高分时触发（显式 P0 允许插队）", Priority: 0, DefaultCooldownMS: 8000, PayloadHint: "{ score: 1200 }"},
			{Key: "round_finish", Label: "本局结算", Description: "本局结束结算上报分数时触发", Priority: 1, DefaultCooldownMS: 3000, PayloadHint: "{ score: 800 }"},
		},
		Assets: []protocol.MinigameAssetSlotSpec{
			{
				Key:             "mascot",
				Label:           "主角/图标贴图",
				Default:         "assets/mascot.png",
				RecommendedSize: "128×128 PNG 透明底",
				Description:     "展示在画布中央的可替换角色或道具贴图",
			},
		},
		Texts: []protocol.MinigameTextSlotSpec{
			{Key: "title", Label: "游戏标题", Default: "我的桌宠小游戏", MaxRunes: 24},
			{Key: "subtitle", Label: "开局提示语", Default: "点击下方按钮体验协议联动，或将此模板发给 AI 改造成你的专属游戏", MaxRunes: 80},
		},
	}

	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal template game.json: %w", err)
	}
	manifestJSON = append(manifestJSON, '\n')

	mascotPNG, err := buildPlaceholderMascotPNG()
	if err != nil {
		return nil, fmt.Errorf("generate template mascot png: %w", err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := []struct {
		name string
		data []byte
	}{
		{name: ManifestFileName, data: manifestJSON},
		{name: "index.html", data: []byte(templateIndexHTML)},
		{name: "assets/mascot.png", data: mascotPNG},
		{name: SDKFileName, data: []byte(SDKScriptSource)},
		{name: "readme.txt", data: []byte(templateReadmeText)},
	}
	for _, f := range files {
		w, createErr := zw.Create(f.name)
		if createErr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("create zip entry %s: %w", f.name, createErr)
		}
		if _, writeErr := w.Write(f.data); writeErr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("write zip entry %s: %w", f.name, writeErr)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("finalize template zip: %w", err)
	}
	return buf.Bytes(), nil
}

func buildPlaceholderMascotPNG() ([]byte, error) {
	const size = 128
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy := float64(size)/2.0, float64(size)/2.0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			distSq := dx*dx + dy*dy
			switch {
			case distSq <= 54*54 && distSq >= 48*48:
				img.SetNRGBA(x, y, color.NRGBA{R: 90, G: 62, B: 43, A: 255})
			case distSq < 48*48:
				img.SetNRGBA(x, y, color.NRGBA{R: 251, G: 205, B: 96, A: 255})
			default:
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
			}
		}
	}
	// Draw two cute eyes and a smile pixel band.
	for y := 50; y <= 60; y++ {
		for x := 44; x <= 52; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 62, G: 41, B: 28, A: 255})
		}
		for x := 76; x <= 84; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 62, G: 41, B: 28, A: 255})
		}
	}
	for x := 54; x <= 74; x++ {
		img.SetNRGBA(x, 76, color.NRGBA{R: 217, G: 75, B: 62, A: 255})
		img.SetNRGBA(x, 77, color.NRGBA{R: 217, G: 75, B: 62, A: 255})
		img.SetNRGBA(x, 78, color.NRGBA{R: 217, G: 75, B: 62, A: 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

const templateIndexHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>小游戏协议模板</title>
  <style>
    * { box-sizing: border-box; user-select: none; }
    html, body {
      margin: 0;
      width: 100%;
      height: 100%;
      overflow: hidden;
      font-family: "Microsoft YaHei", "PingFang SC", system-ui, sans-serif;
      background: linear-gradient(180deg, #fffaf0 0%, #f8ebd2 100%);
      color: #3e291c;
    }
    .wrap {
      display: flex;
      flex-direction: column;
      height: 100%;
      padding: 16px;
      gap: 10px;
    }
    .card {
      background: rgba(255, 253, 248, 0.92);
      border: 2px solid #5a3e2b;
      border-radius: 16px;
      padding: 12px;
      box-shadow: 0 3px 0 rgba(90, 62, 43, 0.16);
    }
    .header {
      display: flex;
      align-items: center;
      gap: 12px;
    }
    .avatar {
      width: 64px;
      height: 64px;
      border-radius: 14px;
      border: 1.5px dashed #b98b55;
      background: #fff6e0;
      object-fit: contain;
      flex-shrink: 0;
    }
    .title { font-size: 16px; font-weight: 800; margin: 0 0 4px; }
    .sub { font-size: 11px; color: #7b5d47; margin: 0; line-height: 1.45; }
    .meta {
      display: flex;
      justify-content: space-between;
      font-size: 12px;
      font-weight: 700;
      padding: 8px 12px;
    }
    .grid {
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 8px;
      flex: 1;
      align-content: start;
    }
    button {
      border: 1.5px solid #5a3e2b;
      border-radius: 12px;
      background: #fffdf8;
      color: #3e291c;
      font-size: 12px;
      font-weight: 700;
      padding: 10px 8px;
      cursor: pointer;
    }
    button:hover { background: #fff0c4; }
    button.primary { background: #f8d274; }
    button.danger { background: #ffe4e1; color: #9c2b21; border-color: #c84b3e; }
    .log {
      font-size: 11px;
      color: #6b4e38;
      min-height: 40px;
      line-height: 1.4;
    }
  </style>
</head>
<body>
  <div class="wrap">
    <div class="card header">
      <img id="mascotImg" class="avatar" src="assets/mascot.png" alt="mascot" />
      <div>
        <h1 id="gameTitle" class="title">我的桌宠小游戏</h1>
        <p id="gameSubtitle" class="sub">点击按钮触发协议事件并上报分数</p>
      </div>
    </div>

    <div class="card meta">
      <span>当前分：<strong id="scoreVal">0</strong></span>
      <span>最高分：<strong id="bestVal">0</strong></span>
      <span id="muteVal">音效：开</span>
    </div>

    <div class="grid">
      <button class="primary" data-action="start">开局加油</button>
      <button data-action="catch">钓到好鱼 (+200)</button>
      <button data-action="combo">连击暴击 (+120)</button>
      <button class="danger" data-action="crisis">紧急状况 (P0)</button>
      <button class="primary" data-action="record">刷新纪录 (P0)</button>
      <button class="danger" data-action="finish">本局结算</button>
    </div>

    <div id="statusLog" class="card log">等待宿主 SDK 初始化...</div>
  </div>

  <script src="/minigames/sdk/pet-game-sdk.js" onerror="var s=document.createElement('script');s.src='pet-game-sdk.js';document.head.appendChild(s);"></script>
  <script>
    (function () {
      var score = 0;
      var highScore = 0;
      var muted = false;

      var mascotImg = document.getElementById("mascotImg");
      var titleEl = document.getElementById("gameTitle");
      var subEl = document.getElementById("gameSubtitle");
      var scoreEl = document.getElementById("scoreVal");
      var bestEl = document.getElementById("bestVal");
      var muteEl = document.getElementById("muteVal");
      var logEl = document.getElementById("statusLog");

      function log(msg) {
        logEl.textContent = msg;
      }

      function renderMeta() {
        scoreEl.textContent = String(score);
        bestEl.textContent = String(highScore);
        muteEl.textContent = muted ? "音效：静音" : "音效：开";
      }

      function applyOverrides(cfg) {
        var sdk = window.PetGame;
        if (!sdk) return;
        var mascotUrl = sdk.getAsset("mascot");
        if (mascotUrl) {
          mascotImg.src = mascotUrl;
        }
        titleEl.textContent = sdk.getText("title", "我的桌宠小游戏");
        subEl.textContent = sdk.getText("subtitle", "点击按钮体验协议事件联动");
        if (cfg && typeof cfg.highScore === "number") {
          highScore = Math.max(0, Math.floor(cfg.highScore));
        }
        if (cfg && typeof cfg.muted === "boolean") {
          muted = cfg.muted;
        }
        renderMeta();
      }

      mascotImg.addEventListener("error", function () {
        if (!mascotImg.dataset.fallback) {
          mascotImg.dataset.fallback = "1";
          mascotImg.src = "assets/mascot.png";
        }
      });

      function fire(eventKey, payload, label) {
        if (window.PetGame) {
          window.PetGame.emit(eventKey, payload || {});
        }
        log("已上报自定义事件：" + label + " (" + eventKey + ")");
      }

      document.querySelectorAll("button[data-action]").forEach(function (btn) {
        btn.addEventListener("click", function () {
          var act = btn.getAttribute("data-action");
          if (act === "start") {
            score = 0;
            renderMeta();
            fire("round_start", { score: 0 }, "开局加油");
          } else if (act === "catch") {
            score += 200;
            renderMeta();
            fire("catch_fish", { score: score }, "钓到好鱼");
          } else if (act === "combo") {
            score += 120;
            renderMeta();
            fire("lucky_combo", { combo: 5, score: score }, "连击暴击");
          } else if (act === "crisis") {
            fire("crisis_alert", { hp: 1, score: score }, "紧急状况");
          } else if (act === "record") {
            score = Math.max(score + 300, highScore + 100);
            highScore = score;
            renderMeta();
            if (window.PetGame) {
              window.PetGame.reportScore(score, { source: "record_test" });
            }
            fire("new_record", { score: score }, "刷新纪录");
          } else if (act === "finish") {
            if (score > highScore) highScore = score;
            renderMeta();
            if (window.PetGame) {
              window.PetGame.reportScore(score, { source: "round_finish" });
            }
            fire("round_finish", { score: score }, "本局结算");
          }
        });
      });

      if (window.PetGame) {
        window.PetGame.onInit(function (cfg) {
          applyOverrides(cfg);
          log("SDK 已就绪，已同步宿主主题、静音与 L2 素材/文案");
        });
        window.PetGame.onControl(function (msg) {
          if (!msg || !msg.action) return;
          if (msg.action === "restart") {
            score = 0;
            renderMeta();
            log("收到宿主指令：重新开始");
          } else if (msg.action === "set_muted") {
            muted = Boolean(msg.muted);
            renderMeta();
            log(muted ? "收到宿主指令：已静音" : "收到宿主指令：恢复音效");
          } else if (msg.action === "reload_overrides") {
            applyOverrides(msg);
            log("收到宿主指令：已热更新素材与文案");
          } else if (msg.action === "sync_score") {
            if (typeof msg.highScore === "number") {
              highScore = Math.max(0, Math.floor(msg.highScore));
              renderMeta();
            }
          } else if (msg.action === "pause") {
            log("收到宿主指令：已暂停");
          } else if (msg.action === "resume") {
            log("收到宿主指令：继续运行");
          }
        });
        window.PetGame.ready({ template: true });
      }
    })();
  </script>
</body>
</html>
`

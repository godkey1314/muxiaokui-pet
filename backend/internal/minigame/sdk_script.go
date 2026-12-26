package minigame

// SDKScriptSource is the zero-dependency sandbox iframe bridge hosted at /minigames/sdk/pet-game-sdk.js.
const SDKScriptSource = `(function (global) {
  "use strict";
  var CHANNEL = "muxiaokui-pet-game-v1";
  var state = {
    initialized: false,
    config: {
      gameId: "",
      theme: "cream",
      highScore: 0,
      muted: false,
      assets: {},
      texts: {},
      petAvatarUrl: "",
      state: Object.create(null)
    }
  };
  var initListeners = [];
  var controlListeners = [];

  function postToHost(payload) {
    if (!global.parent || global.parent === global) {
      return;
    }
    try {
      global.parent.postMessage(payload, "*");
    } catch (_err) {
      // Ignore cross-frame messaging error when run standalone.
    }
  }

  function cloneState() {
    return JSON.parse(JSON.stringify(state.config.state));
  }

  function cloneConfig() {
    return {
      gameId: state.config.gameId,
      theme: state.config.theme,
      highScore: state.config.highScore,
      muted: state.config.muted,
      assets: Object.assign({}, state.config.assets),
      texts: Object.assign({}, state.config.texts),
      petAvatarUrl: state.config.petAvatarUrl,
      state: cloneState()
    };
  }

  function applyPartialConfig(data) {
    if (!data || typeof data !== "object") return;
    if (typeof data.gameId === "string") state.config.gameId = data.gameId;
    if (typeof data.theme === "string") state.config.theme = data.theme;
    if (typeof data.highScore === "number" && Number.isFinite(data.highScore)) {
      state.config.highScore = Math.max(0, Math.floor(data.highScore));
    }
    if (typeof data.muted === "boolean") state.config.muted = data.muted;
    if (data.assets && typeof data.assets === "object") {
      state.config.assets = Object.assign({}, data.assets);
    }
    if (data.texts && typeof data.texts === "object") {
      state.config.texts = Object.assign({}, data.texts);
    }
    if (typeof data.petAvatarUrl === "string") state.config.petAvatarUrl = data.petAvatarUrl;
    if (data.state && typeof data.state === "object" && !Array.isArray(data.state)) {
      var incoming = JSON.parse(JSON.stringify(data.state));
      var nextState = Object.create(null);
      Object.keys(incoming).forEach(function (k) { nextState[k] = incoming[k]; });
      state.config.state = nextState;
    }
  }

  global.addEventListener("message", function (ev) {
    if (ev.source !== global.parent) return;
    var msg = ev.data;
    if (!msg || typeof msg !== "object" || msg.channel !== CHANNEL) return;
    if (msg.type === "init") {
      applyPartialConfig(msg);
      state.initialized = true;
      var snap = cloneConfig();
      for (var i = 0; i < initListeners.length; i++) {
        try { initListeners[i](snap); } catch (_e) {}
      }
      return;
    }
    if (msg.type === "control") {
      applyPartialConfig(msg);
      var ctrl = Object.assign({}, msg);
      for (var j = 0; j < controlListeners.length; j++) {
        try { controlListeners[j](ctrl); } catch (_e) {}
      }
    }
  });

  global.PetGame = Object.freeze({
    channel: CHANNEL,
    ready: function (meta) {
      postToHost({ channel: CHANNEL, type: "ready", meta: meta && typeof meta === "object" ? meta : {} });
    },
    emit: function (eventKey, payload) {
      if (typeof eventKey !== "string" || !eventKey.trim()) return;
      postToHost({
        channel: CHANNEL,
        type: "event",
        eventKey: eventKey.trim(),
        payload: payload && typeof payload === "object" ? payload : {}
      });
    },
    reportScore: function (score, meta) {
      var n = typeof score === "number" && Number.isFinite(score) ? Math.max(0, Math.floor(score)) : 0;
      postToHost({
        channel: CHANNEL,
        type: "report_score",
        score: n,
        meta: meta && typeof meta === "object" ? meta : {}
      });
    },
    getAsset: function (key) {
      if (typeof key !== "string" || !key) return "";
      var val = state.config.assets[key];
      return typeof val === "string" ? val : "";
    },
    getText: function (key, fallback) {
      if (typeof key !== "string" || !key) return typeof fallback === "string" ? fallback : "";
      var val = state.config.texts[key];
      if (typeof val === "string" && val.length > 0) return val;
      return typeof fallback === "string" ? fallback : "";
    },
    getConfig: function () {
      return cloneConfig();
    },
    getState: function (key) {
      if (typeof key !== "string" || !key) return null;
      if (!Object.prototype.hasOwnProperty.call(state.config.state, key)) return null;
      return JSON.parse(JSON.stringify(state.config.state[key]));
    },
    saveState: function (key, value) {
      if (typeof key !== "string" || !key) return;
      var stored = null;
      if (value !== null && value !== undefined) {
        try {
          stored = JSON.parse(JSON.stringify(value));
        } catch (_err) {
          return;
        }
        // JSON.stringify(NaN/Infinity) yields "null": only an explicit null deletes a key.
        if (stored === null) return;
      }
      if (stored === null) {
        delete state.config.state[key];
      } else {
        state.config.state[key] = stored;
      }
      postToHost({ channel: CHANNEL, type: "state_set", key: key, value: stored });
    },
    onInit: function (fn) {
      if (typeof fn !== "function") return function () {};
      initListeners.push(fn);
      if (state.initialized) {
        try { fn(cloneConfig()); } catch (_e) {}
      }
      return function () {
        var idx = initListeners.indexOf(fn);
        if (idx >= 0) initListeners.splice(idx, 1);
      };
    },
    onControl: function (fn) {
      if (typeof fn !== "function") return function () {};
      controlListeners.push(fn);
      return function () {
        var idx = controlListeners.indexOf(fn);
        if (idx >= 0) controlListeners.splice(idx, 1);
      };
    }
  });
})(window);
`

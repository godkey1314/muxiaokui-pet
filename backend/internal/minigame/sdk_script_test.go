package minigame

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSDKScriptStateBridge executes the real embedded pet-game-sdk.js under Node with a fake host
// window to verify the save-state bridge contract (init.state, getState, saveState, state_set).
func TestSDKScriptStateBridge(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node executable not found in PATH (required to run pet-game-sdk.js): %v", err)
	}
	dir := t.TempDir()
	sdkPath := filepath.Join(dir, "pet-game-sdk.js")
	if err := os.WriteFile(sdkPath, []byte(SDKScriptSource), 0o600); err != nil {
		t.Fatalf("write sdk script: %v", err)
	}
	driverPath := filepath.Join(dir, "driver.mjs")
	if err := os.WriteFile(driverPath, []byte(sdkStateDriverJS), 0o600); err != nil {
		t.Fatalf("write sdk driver: %v", err)
	}
	cmd := exec.Command(nodePath, driverPath, sdkPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sdk state bridge driver failed: %v\n%s", err, string(out))
	}
}

const sdkStateDriverJS = `import assert from "node:assert/strict";
import fs from "node:fs";
import vm from "node:vm";

const plain = (v) => JSON.parse(JSON.stringify(v));
const sdkSource = fs.readFileSync(process.argv[2], "utf8");
const posted = [];
const hostWindow = { postMessage(msg) { posted.push(msg); } };
const listeners = [];
const sdkWindow = {
  parent: hostWindow,
  addEventListener(type, fn) { if (type === "message") listeners.push(fn); },
};
vm.runInNewContext(sdkSource, { window: sdkWindow }, { filename: "pet-game-sdk.js" });
const sdk = sdkWindow.PetGame;
assert.ok(sdk && typeof sdk.getState === "function" && typeof sdk.saveState === "function", "PetGame state API exposed");

assert.equal(sdk.getState("save"), null, "getState returns null before init");
sdk.ready({ game: "demo" });
assert.deepEqual(plain(posted.at(-1)), { channel: "muxiaokui-pet-game-v1", type: "ready", meta: { game: "demo" } });

const inits = [];
sdk.onInit((cfg) => inits.push(cfg));
const controls = [];
sdk.onControl((msg) => controls.push(msg));
function deliver(msg) { for (const fn of listeners) fn({ source: hostWindow, data: msg }); }

deliver({
  channel: "muxiaokui-pet-game-v1", type: "init", gameId: "local-demo", theme: "cream",
  highScore: 120, muted: false, assets: { hero: "/h.png" }, texts: { title: "演示" }, petAvatarUrl: "",
  state: { save: { level: 3 }, flag: true },
});
assert.equal(inits.length, 1, "init listener invoked");
assert.deepEqual(plain(inits[0].state), { save: { level: 3 }, flag: true }, "init callback receives state map");
assert.equal(inits[0].highScore, 120);
inits[0].state.save.level = 999;
assert.deepEqual(plain(sdk.getState("save")), { level: 3 }, "getState returns a deep clone of stored state");
const read = sdk.getState("save");
read.level = 777;
assert.deepEqual(plain(sdk.getState("save")), { level: 3 }, "mutating getState result does not change stored value");
assert.equal(sdk.getState("missing"), null, "unknown key returns null");

sdk.saveState("save", { level: 4 });
assert.deepEqual(plain(posted.at(-1)), { channel: "muxiaokui-pet-game-v1", type: "state_set", key: "save", value: { level: 4 } }, "saveState posts state_set with value");
assert.deepEqual(plain(sdk.getState("save")), { level: 4 }, "saveState updates local state immediately");
const saved = { nested: { n: 1 } };
sdk.saveState("copy", saved);
saved.nested.n = 2;
assert.deepEqual(plain(sdk.getState("copy")), { nested: { n: 1 } }, "saveState stores a deep copy");

sdk.saveState("save", null);
assert.deepEqual(plain(posted.at(-1)), { channel: "muxiaokui-pet-game-v1", type: "state_set", key: "save", value: null }, "null deletes key and posts null");
assert.equal(sdk.getState("save"), null, "deleted key reads as null");

const before = posted.length;
const circular = {};
circular.self = circular;
sdk.saveState("bad", circular);
assert.equal(posted.length, before, "unserializable value is ignored without posting");
assert.equal(sdk.getState("bad"), null);

sdk.saveState("keep", { alive: true });
const beforeNonFinite = posted.length;
sdk.saveState("keep", Number.NaN);
sdk.saveState("keep", Number.POSITIVE_INFINITY);
assert.equal(posted.length, beforeNonFinite, "non-finite numbers are ignored without posting");
assert.deepEqual(plain(sdk.getState("keep")), { alive: true }, "non-finite numbers must not delete the stored key");

sdk.saveState("__proto__", { proto: 1 });
assert.deepEqual(plain(posted.at(-1)), { channel: "muxiaokui-pet-game-v1", type: "state_set", key: "__proto__", value: { proto: 1 } }, "__proto__ key is saved like any other key");
assert.deepEqual(plain(sdk.getState("__proto__")), { proto: 1 }, "__proto__ is stored as an own key");
sdk.saveState("__proto__", null);
assert.equal(sdk.getState("__proto__"), null, "__proto__ key can be deleted");

deliver({ channel: "muxiaokui-pet-game-v1", type: "control", action: "set_muted", muted: true });
assert.equal(controls.length, 1);
assert.equal(controls[0].action, "set_muted");
assert.deepEqual(plain(sdk.getState("flag")), true, "control message keeps existing state");

deliver({ channel: "muxiaokui-pet-game-v1", type: "init", gameId: "local-demo", state: { fresh: [1, 2] } });
assert.deepEqual(plain(sdk.getState("fresh")), [1, 2], "second init replaces state map");
assert.equal(sdk.getState("flag"), null, "second init drops keys absent from new state map");

deliver({ channel: "other", type: "init", state: { hack: 1 } });
assert.equal(sdk.getState("hack"), null, "wrong channel ignored");
const cfg = sdk.getConfig();
assert.equal(cfg.gameId, "local-demo");
assert.equal(cfg.muted, true);

hostWindow.postMessage = () => { throw new Error("parent closed"); };
assert.doesNotThrow(() => sdk.ready({}), "ready tolerates a throwing parent.postMessage");
assert.doesNotThrow(() => sdk.saveState("afterThrow", 1), "saveState tolerates a throwing parent.postMessage");
assert.equal(sdk.getState("afterThrow"), 1, "local state still updates when postMessage throws");

console.log("sdk state bridge OK");
`

import { openExternalUrl } from "./desktopBridge.ts";

let passed = 0;

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (!Object.is(actual, expected)) {
		throw new Error(
			`${message}\n  expected: ${JSON.stringify(expected)}\n  actual:   ${JSON.stringify(actual)}`,
		);
	}
}

function runSuite(name: string, fn: () => void): void {
	try {
		fn();
		passed += 1;
	} catch (err) {
		console.error(`FAIL [${name}]:`, err);
		throw err;
	}
}

interface FakeWindow {
	__MUXIAOKUI_DESKTOP__?: { mode?: string };
	chrome?: { webview?: { postMessage?: (message: string) => void } };
	open: (url?: string | URL, target?: string, features?: string) => Window | null;
}

function installWindow(fake: FakeWindow | undefined): void {
	Object.defineProperty(globalThis, "window", {
		value: fake,
		configurable: true,
		writable: true,
	});
}

runSuite("pet shell routes through postPetBridgeMessage", () => {
	const posted: string[] = [];
	const opened: string[] = [];
	installWindow({
		__MUXIAOKUI_DESKTOP__: { mode: "pet" },
		chrome: { webview: { postMessage: (m) => posted.push(m) } },
		open: (url) => {
			opened.push(String(url));
			return null;
		},
	});
	openExternalUrl("  https://v.douyin.com/DXybEuGJYG0/  ");
	assertEqual(posted.length, 1, "pet shell must post one bridge message");
	assertEqual(
		posted[0],
		JSON.stringify({ type: "pet-open-url", url: "https://v.douyin.com/DXybEuGJYG0/" }),
		"bridge message payload",
	);
	assertEqual(opened.length, 0, "pet shell must not call window.open");
});

runSuite("browser preview opens new tab with noopener", () => {
	const calls: { url: string; target: string; features: string }[] = [];
	installWindow({
		open: (url, target, features) => {
			calls.push({ url: String(url), target: String(target), features: String(features) });
			return null;
		},
	});
	openExternalUrl("https://v.douyin.com/DXybEuGJYG0/");
	assertEqual(calls.length, 1, "browser mode must call window.open once");
	assertEqual(calls[0].url, "https://v.douyin.com/DXybEuGJYG0/", "opened url");
	assertEqual(calls[0].target, "_blank", "target");
	assertEqual(calls[0].features, "noopener,noreferrer", "features");
});

runSuite("non-https links are ignored in both modes", () => {
	const posted: string[] = [];
	const opened: string[] = [];
	const fake: FakeWindow = {
		chrome: { webview: { postMessage: (m) => posted.push(m) } },
		open: (url) => {
			opened.push(String(url));
			return null;
		},
	};
	installWindow(fake);
	for (const bad of ["http://v.douyin.com/x", "javascript:alert(1)", "file:///c:/a", ""]) {
		openExternalUrl(bad);
	}
	fake.__MUXIAOKUI_DESKTOP__ = { mode: "pet" };
	for (const bad of ["http://v.douyin.com/x", "javascript:alert(1)"]) {
		openExternalUrl(bad);
	}
	assertEqual(posted.length, 0, "no bridge message for non-https");
	assertEqual(opened.length, 0, "no window.open for non-https");
});

runSuite("missing window is a safe no-op", () => {
	installWindow(undefined);
	openExternalUrl("https://v.douyin.com/DXybEuGJYG0/");
});

console.log(`PASS: player/src/bridge/desktopBridge.test.ts (${passed} test suites passed)`);

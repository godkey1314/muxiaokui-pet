import {
	PROJECT_DOWNLOAD_SHORT_DISPLAY,
	PROJECT_DOWNLOAD_SHORT_URL,
	PROJECT_GITHUB_REPO_DISPLAY,
	PROJECT_GITHUB_REPO_URL,
	PROJECT_SHARE_COPY_TEXT,
	openProjectExternalUrl,
} from "./projectLinks.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function testProjectLinkConstantsAndBridgeRouting(): void {
	assert(
		PROJECT_GITHUB_REPO_URL.endsWith(PROJECT_GITHUB_REPO_DISPLAY),
		"GitHub URL should include display repo path",
	);
	assert(
		PROJECT_DOWNLOAD_SHORT_URL.endsWith(PROJECT_DOWNLOAD_SHORT_DISPLAY),
		"Download URL should include short path",
	);
	assert(
		PROJECT_SHARE_COPY_TEXT.includes(PROJECT_DOWNLOAD_SHORT_URL),
		"Share copy text must include official short download URL",
	);

	// 1. Non-HTTPS schemes must be rejected.
	assertEqual(
		openProjectExternalUrl("javascript:alert(1)", { open: () => null }),
		false,
		"non-https scheme must be rejected",
	);
	assertEqual(
		openProjectExternalUrl("  ", { open: () => null }),
		false,
		"blank url must be rejected",
	);

	// 2. Player WebView2 shell routes through pet-open-url.
	const petMessages: string[] = [];
	const okPet = openProjectExternalUrl(PROJECT_GITHUB_REPO_URL, {
		__MUXIAOKUI_DESKTOP__: { mode: "pet" },
		chrome: {
			webview: {
				postMessage: (msg) => petMessages.push(msg),
			},
		},
	});
	assertEqual(okPet, true, "pet mode should return true");
	assertEqual(petMessages.length, 1, "pet mode should post 1 bridge message");
	assertEqual(
		petMessages[0],
		JSON.stringify({ type: "pet-open-url", url: PROJECT_GITHUB_REPO_URL }),
		"pet mode payload mismatch",
	);

	// 3. Studio WebView2 shell routes through open-external-url.
	const studioMessages: string[] = [];
	const okStudio = openProjectExternalUrl(PROJECT_DOWNLOAD_SHORT_URL, {
		__MUXIAOKUI_DESKTOP__: { mode: "studio" },
		chrome: {
			webview: {
				postMessage: (msg) => studioMessages.push(msg),
			},
		},
	});
	assertEqual(okStudio, true, "studio mode should return true");
	assertEqual(studioMessages.length, 1, "studio mode should post 1 bridge message");
	assertEqual(
		studioMessages[0],
		JSON.stringify({ type: "open-external-url", url: PROJECT_DOWNLOAD_SHORT_URL }),
		"studio mode payload mismatch",
	);

	// 4. Standalone browser tab falls back to window.open with noopener,noreferrer.
	let openedArgs: [unknown, unknown, unknown] | null = null;
	const okBrowser = openProjectExternalUrl(PROJECT_GITHUB_REPO_URL, {
		open: (u, target, features) => {
			openedArgs = [u, target, features];
			return null;
		},
	});
	assertEqual(okBrowser, true, "standalone browser should return true");
	assertEqual(
		JSON.stringify(openedArgs),
		JSON.stringify([PROJECT_GITHUB_REPO_URL, "_blank", "noopener,noreferrer"]),
		"window.open arguments mismatch",
	);
}

testProjectLinkConstantsAndBridgeRouting();
console.log("projectLinks.test.ts passed");

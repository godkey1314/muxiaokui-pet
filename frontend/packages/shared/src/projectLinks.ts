const HTTPS_SCHEME = "https:";
const URL_SEP = "//";

export const PROJECT_GITHUB_REPO_DISPLAY = "github.com/godkey1314/muxiaokui-pet";
export const PROJECT_DOWNLOAD_SHORT_DISPLAY = "pet.mengdaidai.cn/download";

export const PROJECT_GITHUB_REPO_URL = `${HTTPS_SCHEME}${URL_SEP}${PROJECT_GITHUB_REPO_DISPLAY}`;
export const PROJECT_DOWNLOAD_SHORT_URL = `${HTTPS_SCHEME}${URL_SEP}${PROJECT_DOWNLOAD_SHORT_DISPLAY}`;
export const PROJECT_SHARE_COPY_TEXT = `沐小葵开源 AI 桌宠（Windows 一键安装包下载）：${PROJECT_DOWNLOAD_SHORT_URL}`;

interface DesktopBridgeWindowLike {
	__MUXIAOKUI_DESKTOP__?: {
		mode?: string;
	};
	chrome?: {
		webview?: {
			postMessage?: (message: string) => void;
		};
	};
	open?: (url?: string | URL, target?: string, features?: string) => unknown;
}

/**
 * Opens an official external HTTPS project link in the user's system default browser.
 * Routes through the Go WebView2 ShellExecuteW bridge in Studio/Player desktop shells so
 * chromeless WebView2 windows are never hijacked or blocked by loopback navigation guards.
 */
export function openProjectExternalUrl(
	url: string,
	winOverride?: DesktopBridgeWindowLike | null,
): boolean {
	const trimmed = url.trim();
	if (!trimmed.toLowerCase().startsWith(`${HTTPS_SCHEME}${URL_SEP}`)) {
		return false;
	}
	const win: DesktopBridgeWindowLike | null =
		winOverride !== undefined
			? winOverride
			: typeof window !== "undefined"
				? (window as unknown as DesktopBridgeWindowLike)
				: null;
	if (!win) {
		return false;
	}
	const mode = win.__MUXIAOKUI_DESKTOP__?.mode;
	const post = win.chrome?.webview?.postMessage;
	if (mode === "pet" && typeof post === "function") {
		post(JSON.stringify({ type: "pet-open-url", url: trimmed }));
		return true;
	}
	if (mode === "studio" && typeof post === "function") {
		post(JSON.stringify({ type: "open-external-url", url: trimmed }));
		return true;
	}
	if (typeof win.open === "function") {
		win.open(trimmed, "_blank", "noopener,noreferrer");
		return true;
	}
	return false;
}

/** Copies plain text to the system clipboard with an execCommand fallback for WebView2 contexts. */
export async function copyProjectTextToClipboard(text: string): Promise<boolean> {
	const trimmed = text.trim();
	if (trimmed.length === 0) {
		return false;
	}
	if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
		try {
			await navigator.clipboard.writeText(trimmed);
			return true;
		} catch {
			// Fall back to temporary textarea selection below.
		}
	}
	if (typeof document === "undefined" || !document.body) {
		return false;
	}
	const textarea = document.createElement("textarea");
	textarea.value = trimmed;
	textarea.setAttribute("readonly", "true");
	textarea.style.position = "fixed";
	textarea.style.left = "-9999px";
	textarea.style.opacity = "0";
	document.body.appendChild(textarea);
	try {
		textarea.select();
		return document.execCommand("copy");
	} catch {
		return false;
	} finally {
		document.body.removeChild(textarea);
	}
}

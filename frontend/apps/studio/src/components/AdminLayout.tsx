import {
	PROJECT_GITHUB_REPO_URL,
	PROJECT_SHARE_COPY_TEXT,
	copyProjectTextToClipboard,
	openProjectExternalUrl,
} from "@muxiaokui/shared";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { resolvePlayerUrl } from "../utils/format";
import { ZineButton, ZineTicket } from "./ZineUI";

export type StudioNavKey = "dsh" | "live2d" | "voice" | "minigames" | "status";

interface NavItem {
	key: StudioNavKey;
	label: string;
	hint: string;
	icon: ReactNode;
}

function NavIcon({ children }: { children: ReactNode }) {
	return (
		<svg
			width={16}
			height={16}
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth={1.9}
			aria-hidden="true"
		>
			{children}
		</svg>
	);
}

const NAV_ITEMS: NavItem[] = [
	{
		key: "dsh",
		label: "DSH 控制台",
		hint: "对话、记忆、角色卡、插件与模型都在这里管理",
		icon: (
			<NavIcon>
				<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
			</NavIcon>
		),
	},
	{
		key: "live2d",
		label: "Live2D 形象",
		hint: "导入模型、预览表情与动作、设为桌宠形象",
		icon: (
			<NavIcon>
				<circle cx="12" cy="8.5" r="4.5" />
				<path d="M5 20.5a7 7 0 0 1 14 0" />
				<path d="M9.8 8.2h.01M14.2 8.2h.01" strokeLinecap="round" strokeWidth="2.4" />
			</NavIcon>
		),
	},
	{
		key: "voice",
		label: "音色与角色包",
		hint: "参考音色、角色包的创建、导入与导出",
		icon: (
			<NavIcon>
				<path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3z" />
				<path d="M19 10v2a7 7 0 0 1-14 0v-2M12 19v3" />
			</NavIcon>
		),
	},
	{
		key: "minigames",
		label: "小游戏",
		hint: "小游戏接入协议、试玩调试、陪玩事件绑定与换肤",
		icon: (
			<NavIcon>
				<rect x="2.5" y="6.5" width="19" height="11" rx="4" />
				<path d="M7 10v4M5 12h4" strokeLinecap="round" />
				<circle cx="15.5" cy="11" r="1" fill="currentColor" stroke="none" />
				<circle cx="17.8" cy="13.2" r="1" fill="currentColor" stroke="none" />
			</NavIcon>
		),
	},
	{
		key: "status",
		label: "运行状态",
		hint: "实时资源监控、运行组件准备与功能自检",
		icon: (
			<NavIcon>
				<path d="M22 12h-4l-3 9L9 3l-3 9H2" />
			</NavIcon>
		),
	},
];

interface AdminLayoutProps {
	activeKey: StudioNavKey;
	onSelectNav: (key: StudioNavKey) => void;
	colorMode: "dark" | "light";
	onToggleColorMode: () => void;
	runtimeReadyCount: number | null;
	runtimeTotalCount: number | null;
	children: ReactNode;
}

export function AdminLayout({
	activeKey,
	onSelectNav,
	colorMode,
	onToggleColorMode,
	runtimeReadyCount,
	runtimeTotalCount,
	children,
}: AdminLayoutProps) {
	const [copiedShare, setCopiedShare] = useState(false);
	const copyTimerRef = useRef<number | null>(null);

	useEffect(() => {
		return () => {
			if (copyTimerRef.current !== null) {
				window.clearTimeout(copyTimerRef.current);
			}
		};
	}, []);

	async function handleCopyShareLink() {
		const ok = await copyProjectTextToClipboard(PROJECT_SHARE_COPY_TEXT);
		if (!ok) {
			return;
		}
		setCopiedShare(true);
		if (copyTimerRef.current !== null) {
			window.clearTimeout(copyTimerRef.current);
		}
		copyTimerRef.current = window.setTimeout(() => {
			copyTimerRef.current = null;
			setCopiedShare(false);
		}, 2200);
	}

	return (
		<div
			data-theme="zine"
			data-color-mode={colorMode}
			data-expressiveness="playful"
			className="zine-desk flex h-screen w-screen flex-col overflow-hidden"
		>
			<header className="zine-chrome zine-header flex h-[58px] shrink-0 items-center gap-4 px-5">
				<div className="flex shrink-0 items-center gap-2">
					<span className="text-sm font-extrabold tracking-tight">桌宠工坊 Studio</span>
					<ZineTicket label="管理端" />
				</div>

				<nav
					className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto overflow-y-hidden py-1"
					aria-label="管理端导航"
				>
					{NAV_ITEMS.map((item) => {
						const active = item.key === activeKey;
						return (
							<button
								key={item.key}
								type="button"
								onClick={() => onSelectNav(item.key)}
								title={item.hint}
								aria-current={active ? "page" : undefined}
								className={`zine-nav-item flex items-center gap-2 whitespace-nowrap rounded-lg px-3 py-2 text-xs font-semibold ${
									active ? "is-active" : ""
								}`}
							>
								<span className="shrink-0">{item.icon}</span>
								<span>{item.label}</span>
							</button>
						);
					})}
				</nav>

				<div className="flex shrink-0 items-center gap-2">
					<span
						className="hidden text-[11px] font-semibold opacity-75 lg:inline"
						title="内置运行组件准备情况"
					>
						{runtimeReadyCount === null || runtimeTotalCount === null
							? "组件 检查中…"
							: `组件 ${runtimeReadyCount} / ${runtimeTotalCount}`}
					</span>
					<ZineButton
						variant="chrome"
						size="sm"
						onClick={() => openProjectExternalUrl(PROJECT_GITHUB_REPO_URL)}
						title="在系统浏览器打开 GitHub 开源仓库"
					>
						GitHub 开源 ↗
					</ZineButton>
					<ZineButton
						variant="chrome"
						size="sm"
						onClick={() => void handleCopyShareLink()}
						title="一键复制安装包高速下载短链发给朋友"
					>
						{copiedShare ? "✓ 已复制短链" : "分享下载链接"}
					</ZineButton>
					<ZineButton
						variant="chrome"
						size="sm"
						onClick={onToggleColorMode}
						title="切换深色与浅色外观"
					>
						{colorMode === "dark" ? "☀ 浅色" : "☾ 深色"}
					</ZineButton>
					<a
						href={resolvePlayerUrl()}
						target="_blank"
						rel="noopener noreferrer"
						className="zine-btn zine-btn-chrome px-3 py-1.5 text-xs no-underline"
					>
						打开桌宠 ↗
					</a>
				</div>
			</header>

			<main className="min-h-0 flex-1 overflow-hidden">{children}</main>
		</div>
	);
}

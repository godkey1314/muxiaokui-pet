import { CompanionApiClient } from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AdminLayout, type StudioNavKey } from "./components/AdminLayout";
import { useConfirm } from "./components/StudioConfirmDialog";
import { useStudioRuntimeEnvSync } from "./hooks/useStudioRuntimeEnvSync";
import { DSHConsolePage } from "./pages/DSHConsolePage";
import { Live2DPage } from "./pages/Live2DPage";
import { MinigamesPage } from "./pages/MinigamesPage";
import { StatusPage } from "./pages/StatusPage";
import { AssetsPage } from "./pages/WorkspacePages";

export function App() {
	const api = useMemo(() => new CompanionApiClient(), []);
	const confirm = useConfirm();

	const [activeNav, setActiveNav] = useState<StudioNavKey>("dsh");
	const [live2dDirty, setLive2dDirty] = useState(false);
	const [assetsDirty, setAssetsDirty] = useState(false);
	const [minigamesDirty, setMinigamesDirty] = useState(false);
	const [voiceSubTabIntent, setVoiceSubTabIntent] = useState<{
		tab: "pack" | "voicepack";
		nonce: number;
	}>({ tab: "pack", nonce: 0 });
	const [colorMode, setColorMode] = useState<"dark" | "light">("dark");

	const prevNavRef = useRef<StudioNavKey>("dsh");
	const contentScrollRef = useRef<HTMLDivElement | null>(null);

	const rt = useStudioRuntimeEnvSync(api);
	const { refreshRuntimeAndEnvSilent } = rt;

	useEffect(() => {
		const prev = prevNavRef.current;
		prevNavRef.current = activeNav;
		if (activeNav !== "dsh") {
			contentScrollRef.current?.scrollTo({ top: 0 });
		}
		if (activeNav === "status" && prev !== "status") {
			refreshRuntimeAndEnvSilent(false);
		}
	}, [activeNav, refreshRuntimeAndEnvSilent]);

	const readyCount = rt.env ? rt.env.runtimes.filter((r) => r.ready).length : null;
	const totalCount = rt.env ? rt.env.runtimes.length : null;

	const handleSelectNav = useCallback(
		(nextNav: StudioNavKey) => {
			if (nextNav === activeNav) {
				return;
			}
			const currentDirty =
				(activeNav === "live2d" && live2dDirty) ||
				(activeNav === "voice" && assetsDirty) ||
				(activeNav === "minigames" && minigamesDirty);
			const commitNav = () => {
				if (activeNav === "live2d") {
					setLive2dDirty(false);
				} else if (activeNav === "voice") {
					setAssetsDirty(false);
				} else if (activeNav === "minigames") {
					setMinigamesDirty(false);
				}
				setActiveNav(nextNav);
			};
			if (!currentDirty) {
				commitNav();
				return;
			}
			void confirm({
				title: "离开当前页面",
				message: "当前页面有未保存的修改，切换页面会丢失未保存内容，确定离开吗？",
				confirmLabel: "确定离开",
				tone: "warning",
			}).then((ok) => {
				if (ok) {
					commitNav();
				}
			});
		},
		[activeNav, live2dDirty, assetsDirty, minigamesDirty, confirm],
	);

	const handleOpenVoicePackDirect = useCallback(() => {
		setLive2dDirty(false);
		setVoiceSubTabIntent((prev) => ({ tab: "voicepack", nonce: prev.nonce + 1 }));
		setActiveNav("voice");
	}, []);

	return (
		<AdminLayout
			activeKey={activeNav}
			onSelectNav={handleSelectNav}
			colorMode={colorMode}
			onToggleColorMode={() => setColorMode((m) => (m === "dark" ? "light" : "dark"))}
			runtimeReadyCount={readyCount}
			runtimeTotalCount={totalCount}
		>
			<div className={activeNav === "dsh" ? "h-full" : "hidden"}>
				<DSHConsolePage
					visible={activeNav === "dsh"}
					onOpenStatus={() => handleSelectNav("status")}
				/>
			</div>

			{activeNav !== "dsh" &&
				(activeNav === "live2d" || activeNav === "voice" || activeNav === "minigames" ? (
					<div
						ref={contentScrollRef}
						className="flex h-full min-h-0 flex-col overflow-y-auto lg:overflow-hidden"
					>
						{rt.errorMsg && (
							<div
								className="mx-4 mt-3 shrink-0 rounded-xl px-4 py-2.5 text-xs font-bold"
								style={{
									background: "var(--color-danger-light)",
									color: "var(--color-danger-text)",
									border: "1.5px solid var(--color-danger)",
								}}
							>
								{rt.errorMsg}
							</div>
						)}

						{activeNav === "live2d" && (
							<Live2DPage
								onOpenVoicePack={handleOpenVoicePackDirect}
								onDirtyChange={setLive2dDirty}
							/>
						)}

						{activeNav === "voice" && (
							<AssetsPage
								initialSubTab={voiceSubTabIntent.tab}
								subTabIntentNonce={voiceSubTabIntent.nonce}
								useMirror={rt.useMirror}
								onDirtyChange={setAssetsDirty}
							/>
						)}

						{activeNav === "minigames" && <MinigamesPage onDirtyChange={setMinigamesDirty} />}
					</div>
				) : (
					<div ref={contentScrollRef} className="h-full overflow-y-auto p-5">
						<div className="mx-auto max-w-[1440px] space-y-5">
							{rt.errorMsg && (
								<div
									className="rounded-xl px-4 py-3 text-xs font-bold"
									style={{
										background: "var(--color-danger-light)",
										color: "var(--color-danger-text)",
										border: "1.5px solid var(--color-danger)",
									}}
								>
									{rt.errorMsg}
								</div>
							)}

							<StatusPage
								visible={activeNav === "status"}
								env={rt.env}
								health={rt.health}
								runtimeItems={rt.runtimeItems}
								bootstrap={rt.bootstrap}
								useMirror={rt.useMirror}
								onToggleMirror={rt.setUseMirror}
								bootstrapBusy={rt.bootstrapBusy}
								onStartBootstrap={() => void rt.handleStartBootstrap()}
								onCancelBootstrap={() => void rt.handleCancelBootstrap()}
								sensoryConfigs={rt.sensoryConfigs}
								onTestSlot={(slot) => api.testSensorySlot(slot)}
								refreshing={rt.loading}
								onRefresh={() => void rt.loadAll(true)}
							/>
						</div>
					</div>
				))}
		</AdminLayout>
	);
}

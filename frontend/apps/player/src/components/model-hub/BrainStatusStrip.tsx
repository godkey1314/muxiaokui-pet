import type {
	CompanionFeatureFlags,
	DSHModelSelection,
	DSHProviderView,
	DSHStatusResponse,
	ModelView,
} from "@muxiaokui/shared";
import { ElapsedSeconds } from "../ElapsedSeconds";
import { type BrainModeTab, friendlyProviderName } from "./modelHubTypes";

export function BrainStatusStrip({
	brainTab,
	onSelectBrainTab,
	brainConfigured,
	effectiveDshStatus,
	isLocalTransitioning,
	isLocalBrainSelected,
	backendLocalStopping,
	isAnyLocalStarting,
	startingLocalModelId,
	localLlmModels,
	localStartedAtMs,
	cancellingLocal,
	onCancelLocalLlm,
	defaultModel,
	activeLocalModelView,
	defaultModelProvider,
	dshStartingSinceMs,
	effectiveFeatures,
	allRuntimesReady,
	restartingDsh,
	onRestartDsh,
}: {
	brainTab: BrainModeTab;
	onSelectBrainTab: (tab: BrainModeTab) => void;
	brainConfigured: boolean;
	effectiveDshStatus: DSHStatusResponse | null;
	isLocalTransitioning: boolean;
	isLocalBrainSelected: boolean;
	backendLocalStopping: boolean;
	isAnyLocalStarting: boolean;
	startingLocalModelId: string | null;
	localLlmModels: readonly ModelView[];
	localStartedAtMs: number;
	cancellingLocal: boolean;
	onCancelLocalLlm: () => Promise<void>;
	defaultModel: DSHModelSelection | undefined;
	activeLocalModelView: ModelView | undefined;
	defaultModelProvider: DSHProviderView | undefined;
	dshStartingSinceMs: number;
	effectiveFeatures: CompanionFeatureFlags;
	allRuntimesReady: boolean;
	restartingDsh: boolean;
	onRestartDsh: () => Promise<void>;
}) {
	const showStrip =
		brainConfigured ||
		effectiveDshStatus?.state === "starting" ||
		isLocalTransitioning ||
		(effectiveDshStatus != null && effectiveDshStatus.state !== "ready") ||
		((brainTab === "local" || isLocalBrainSelected) &&
			effectiveDshStatus?.localLlm?.state === "error");

	return (
		<>
			<div className="flex rounded-xl border border-[#5a3e2b]/20 bg-[#f4ead7] p-0.5">
				{(
					[
						{ value: "local", label: "本机免费" },
						{ value: "api", label: "云端服务" },
					] as const
				).map((opt) => (
					<button
						key={opt.value}
						type="button"
						aria-pressed={brainTab === opt.value}
						onClick={() => onSelectBrainTab(opt.value)}
						className={`flex-1 rounded-lg py-1 text-[11.5px] transition ${
							brainTab === opt.value
								? "bg-[#fffdf8] font-bold text-[#3e291c] shadow-xs"
								: "font-medium text-[#7b5d47] hover:text-[#3e291c]"
						}`}
					>
						{opt.label}
					</button>
				))}
			</div>

			{showStrip && (
				<div className="rounded-xl border border-[#5a3e2b]/16 bg-[#fffdf8] px-2.5 py-1.5 text-[11px] text-[#5a3e2b]">
					{backendLocalStopping ? (
						<div className="flex items-center gap-1.5 text-[#8a5108]">
							<span
								aria-hidden="true"
								className="inline-block h-3 w-3 shrink-0 animate-spin rounded-full border-2 border-current border-t-transparent"
							/>
							<span>正在关闭当前模型…</span>
						</div>
					) : isAnyLocalStarting ? (
						<div className="flex items-center justify-between gap-2">
							<span className="min-w-0 truncate font-medium text-[#8a5108]">
								正在准备{" "}
								{localLlmModels.find((m) => m.id === startingLocalModelId)?.name ??
									startingLocalModelId}
								<ElapsedSeconds startedAtMs={localStartedAtMs} prefix=" " />
							</span>
							<button
								type="button"
								disabled={cancellingLocal}
								onClick={() => void onCancelLocalLlm()}
								className="shrink-0 rounded-md border border-[#5a3e2b]/22 bg-[#fff6e2] px-2 py-0.5 text-[10.5px] font-semibold text-[#5a3e2b] hover:bg-[#ffe8be] disabled:opacity-45"
							>
								{cancellingLocal ? "取消中…" : "取消"}
							</button>
						</div>
					) : brainConfigured && isLocalBrainSelected && defaultModel ? (
						<span className="font-medium">
							当前：{activeLocalModelView?.name ?? defaultModel.model}
						</span>
					) : brainConfigured && defaultModel && defaultModelProvider ? (
						<span className="font-medium">
							当前：{friendlyProviderName(defaultModelProvider)} · {defaultModel.model}
						</span>
					) : effectiveDshStatus?.state === "starting" ? (
						<div className="flex items-center justify-between gap-2 text-[#1f6e50]">
							<span className="truncate font-medium">正在启动对话服务…</span>
							<ElapsedSeconds startedAtMs={dshStartingSinceMs} prefix="" />
						</div>
					) : effectiveDshStatus?.state === "ready" &&
						effectiveDshStatus?.localLlm?.state === "error" ? (
						<span className="text-[#a52b20]">
							{effectiveDshStatus.localLlm.error || "本机模型启动失败"}
						</span>
					) : !effectiveFeatures.aiChatEnabled && effectiveDshStatus?.state === "stopped" ? (
						<span className="text-[#7b5d47]">请先在设置中开启「AI 对话」</span>
					) : (
						<div className="flex items-center justify-between gap-2">
							<span className="truncate text-[#a52b20]">
								{effectiveDshStatus?.error || "对话服务未启动"}
							</span>
							{allRuntimesReady && (
								<button
									type="button"
									disabled={restartingDsh}
									onClick={() => void onRestartDsh()}
									className="pet-candy-btn pet-candy-btn-gold shrink-0 rounded-md px-2 py-0.5 text-[10.5px] font-bold disabled:opacity-45"
								>
									{restartingDsh ? "启动中…" : "启动"}
								</button>
							)}
						</div>
					)}
				</div>
			)}
		</>
	);
}

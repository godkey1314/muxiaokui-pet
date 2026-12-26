import {
	type CompanionApiClient,
	type EnvReport,
	type RuntimeBootstrapStatus,
	calcBootstrapPercent,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";
import { PetAppUpdateCard } from "./PetAppUpdateCard";
import { ToggleSwitch } from "./ToggleSwitch";

export interface PetEnvPanelProps {
	api: CompanionApiClient;
	useMirror: boolean;
	onChangeUseMirror: (next: boolean) => void;
	env: EnvReport | null;
	envChecking: boolean;
	bootstrap: RuntimeBootstrapStatus;
	bootstrapBusy: boolean;
	runtimeError: string | null;
	onRefreshEnv: () => void;
	onRepairRuntime: (useMirror: boolean) => Promise<void>;
	onCancelRuntimeBootstrap: () => Promise<void>;
	onModelsDirChanged?: () => void;
}

export function PetEnvPanel({
	api,
	useMirror,
	onChangeUseMirror,
	env,
	envChecking,
	bootstrap,
	bootstrapBusy,
	runtimeError,
	onRefreshEnv,
	onRepairRuntime,
	onCancelRuntimeBootstrap,
	onModelsDirChanged,
}: PetEnvPanelProps) {
	const [modelsDir, setModelsDir] = useState("./models");
	const [dirInput, setDirInput] = useState("./models");
	const [editingDir, setEditingDir] = useState(false);
	const [savingDir, setSavingDir] = useState(false);
	const [errorMsg, setErrorMsg] = useState<string | null>(null);

	const editingDirRef = useRef(false);
	const loadAbortRef = useRef<AbortController | null>(null);
	const dirSeqRef = useRef(0);

	const updateEditingDir = useCallback((next: boolean) => {
		editingDirRef.current = next;
		setEditingDir(next);
	}, []);

	useEffect(() => {
		loadAbortRef.current?.abort();
		const ctrl = new AbortController();
		loadAbortRef.current = ctrl;
		const seq = ++dirSeqRef.current;
		setErrorMsg(null);
		onRefreshEnv();

		void api
			.getModels(ctrl.signal)
			.then((res) => {
				if (!ctrl.signal.aborted && seq === dirSeqRef.current) {
					setModelsDir(res.modelsDir);
					if (!editingDirRef.current) {
						setDirInput(res.modelsDir);
					}
				}
			})
			.catch((err: unknown) => {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				if (seq === dirSeqRef.current) {
					setErrorMsg(err instanceof Error ? err.message : "暂时无法读取模型目录");
				}
			});

		return () => {
			ctrl.abort();
		};
	}, [api, onRefreshEnv]);

	async function handleSaveDir(e: React.FormEvent<HTMLFormElement>) {
		e.preventDefault();
		const trimmed = dirInput.trim();
		if (savingDir || !trimmed) {
			return;
		}
		setSavingDir(true);
		setErrorMsg(null);
		const seq = ++dirSeqRef.current;
		try {
			const res = await api.setModelsDir(trimmed);
			if (seq !== dirSeqRef.current) {
				return;
			}
			setModelsDir(res.modelsDir);
			setDirInput(res.modelsDir);
			updateEditingDir(false);
			onRefreshEnv();
			onModelsDirChanged?.();
		} catch (err) {
			if (seq === dirSeqRef.current) {
				setErrorMsg(err instanceof Error ? err.message : "更改目录失败");
			}
		} finally {
			if (seq === dirSeqRef.current) {
				setSavingDir(false);
			}
		}
	}

	const totalRuntimes = env?.runtimes.length ?? 0;
	const readyRuntimes = env ? env.runtimes.filter((r) => r.ready).length : 0;
	const allRuntimesReady = Boolean(env) && totalRuntimes > 0 && readyRuntimes === totalRuntimes;
	const runtimePercent = calcBootstrapPercent(bootstrap);
	const runtimeErrDetail =
		allRuntimesReady && !bootstrap.active ? null : bootstrap.error || runtimeError;

	return (
		<div className="mt-2.5 space-y-2.5 text-[#3e291c]">
			{errorMsg && (
				<div
					role="alert"
					className="rounded-xl border border-[#d94b3e]/35 bg-[#ffe5e2] px-2.5 py-1.5 text-[11px] font-medium text-[#a52b20]"
				>
					{errorMsg}
				</div>
			)}

			{/* Device Summary */}
			<div className="flex items-center justify-between gap-2 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] px-3 py-2 text-[11px]">
				<span className="font-semibold text-[#7b5d47]">当前设备</span>
				<span className="truncate font-semibold text-[#3e291c]">
					{env?.primaryGpu
						? `${env.primaryGpu.name.replace(/^AMD Radeon /i, "").replace(/^NVIDIA GeForce /i, "")}${
								env.primaryGpu.vramGb > 0 ? ` · ${env.primaryGpu.vramGb}G` : ""
							}`
						: env
							? "推荐使用云端对话"
							: "检测中…"}
				</span>
			</div>

			{/* Model Folder & Domestic Mirror */}
			<div className="space-y-2 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] px-3 py-2.5">
				<div className="flex items-center justify-between gap-2">
					<span className="text-[11px] font-semibold text-[#3e291c]">
						模型存放位置
						{env?.modelsDiskFreeGb != null ? (
							<span className="ml-1 font-normal text-[#7b5d47]">
								（剩 {env.modelsDiskFreeGb}G）
							</span>
						) : null}
					</span>
					{!editingDir && (
						<button
							type="button"
							onClick={() => updateEditingDir(true)}
							className="rounded-lg border border-[#5a3e2b]/25 bg-[#fff6e2] px-2 py-0.5 text-[10.5px] font-semibold text-[#5a3e2b] transition hover:bg-[#ffe8be]"
						>
							更改
						</button>
					)}
				</div>

				{!editingDir ? (
					<div
						className="truncate rounded-lg bg-[#f6ecda]/70 px-2 py-1 font-mono text-[10.5px] text-[#5a3e2b]"
						title={modelsDir}
					>
						{modelsDir}
					</div>
				) : (
					<form onSubmit={handleSaveDir} className="space-y-1.5">
						<input
							type="text"
							value={dirInput}
							onChange={(e) => setDirInput(e.target.value)}
							placeholder="例如 D:\Models"
							className="w-full rounded-lg border border-[#5a3e2b]/30 bg-white px-2.5 py-1 font-mono text-[11px] text-[#3e291c] focus:border-[#c98722] focus:outline-none"
						/>
						<div className="flex justify-end gap-1.5">
							<button
								type="button"
								onClick={() => {
									setDirInput(modelsDir);
									updateEditingDir(false);
								}}
								className="rounded-lg border border-[#5a3e2b]/22 px-2.5 py-1 text-[10.5px] font-medium text-[#7b5d47] hover:bg-[#5a3e2b]/8"
							>
								取消
							</button>
							<button
								type="submit"
								disabled={savingDir}
								className="pet-candy-btn pet-candy-btn-gold rounded-lg px-2.5 py-1 text-[10.5px] font-bold disabled:opacity-50"
							>
								{savingDir ? "保存中…" : "确定"}
							</button>
						</div>
					</form>
				)}

				<div className="flex items-center justify-between gap-2 border-t border-[#5a3e2b]/12 pt-2">
					<span id="pet-env-mirror-label" className="text-[11px] font-medium text-[#5a3e2b]">
						国内下载加速
					</span>
					<ToggleSwitch
						checked={useMirror}
						tone="cream"
						size="sm"
						ariaLabelledBy="pet-env-mirror-label"
						onChange={onChangeUseMirror}
					/>
				</div>
			</div>

			{/* Runtime Readiness */}
			<div className="space-y-2 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] px-3 py-2.5">
				<div className="flex items-center justify-between gap-2">
					<div className="min-w-0">
						<div className="text-[11px] font-semibold text-[#3e291c]">基础运行组件</div>
						<div className="mt-0.5 text-[10.5px] text-[#7b5d47]">
							{envChecking && !env
								? "正在检查…"
								: bootstrap.active
									? `正在自动准备（${runtimePercent}%）`
									: allRuntimesReady
										? "已全部准备就绪"
										: "有缺少组件，点右侧一键补齐"}
						</div>
					</div>
					{envChecking && !env ? (
						<span className="shrink-0 rounded-full border border-[#5a3e2b]/20 bg-[#fff5e1] px-2 py-0.5 text-[10px] font-semibold text-[#7b5d47]">
							检查中
						</span>
					) : bootstrap.active ? (
						<button
							type="button"
							disabled={bootstrapBusy}
							onClick={() => void onCancelRuntimeBootstrap()}
							className="shrink-0 rounded-lg border border-[#d94b3e]/35 bg-[#ffe5e2] px-2.5 py-1 text-[10.5px] font-semibold text-[#a52b20] hover:bg-[#ffd2cd] disabled:opacity-50"
						>
							{bootstrapBusy ? "停止中…" : "停止"}
						</button>
					) : allRuntimesReady ? (
						<span className="shrink-0 rounded-full border border-[#3e9e7a]/40 bg-[#e6f7f0] px-2 py-0.5 text-[10px] font-bold text-[#1f6e50]">
							正常
						</span>
					) : (
						<button
							type="button"
							disabled={bootstrapBusy}
							onClick={() => void onRepairRuntime(useMirror)}
							className="pet-candy-btn pet-candy-btn-gold shrink-0 rounded-lg px-2.5 py-1 text-[10.5px] font-bold disabled:opacity-50"
						>
							{bootstrapBusy ? "准备中…" : "一键补齐"}
						</button>
					)}
				</div>

				{bootstrap.active && (
					<div className="h-1.5 w-full overflow-hidden rounded-full bg-[#e8dcc6]">
						<div
							className="h-full rounded-full bg-[#3e9e7a] transition-all duration-300"
							style={{ width: `${Math.max(4, Math.min(100, runtimePercent))}%` }}
						/>
					</div>
				)}
				{!bootstrap.active && runtimeErrDetail && (
					<div
						role="alert"
						className="text-[10.5px] leading-snug text-[#a52b20]"
						title={runtimeErrDetail}
					>
						{runtimeErrDetail}
					</div>
				)}
			</div>

			{/* App Version & Seamless Update */}
			<PetAppUpdateCard baseUrl={api.getBaseUrl()} />
		</div>
	);
}

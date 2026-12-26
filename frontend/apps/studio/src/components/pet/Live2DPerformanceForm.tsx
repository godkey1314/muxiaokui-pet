import {
	type Live2DModelLabels,
	PET_ANIMATION_FADE_MAX,
	PET_ANIMATION_FADE_MIN,
	PET_ANIMATION_FPS_MAX,
	PET_ANIMATION_FPS_MIN,
	PET_ASSET_OFFSET_MAX,
	PET_ASSET_OFFSET_MIN,
	PET_ASSET_ROTATION_MAX,
	PET_ASSET_ROTATION_MIN,
	PET_ASSET_SCALE_MAX,
	PET_ASSET_SCALE_MIN,
	type PetAnimationPlacement,
	type PetAnimationView,
	type PetLive2DPerformanceSpec,
	type PetMotionStyle,
	type PetStageEffect,
} from "@muxiaokui/shared";
import { NumericDraftInput } from "./NumericDraftInput";
import { ANIMATION_MOTION_STYLE_OPTIONS } from "./animationPanelUtils";
import { formatExpressionLabel, formatMotionGroupLabel } from "./ruleTemplates";

export const MAX_PERFORMANCE_PROP_OVERLAYS = 4;

export const STAGE_EFFECT_OPTIONS: readonly { value: PetStageEffect; label: string }[] = [
	{ value: "none", label: "无动效" },
	{ value: "bounce", label: "Q弹跳动" },
	{ value: "shake", label: "颤抖摇晃" },
	{ value: "head_wobble", label: "歪头晃脑" },
];

export function formatLive2DPerformanceSummary(
	anim: PetAnimationView,
	modelLabels?: Live2DModelLabels | null,
): string {
	const parts: string[] = [];
	const exp = anim.live2d?.expression?.trim();
	const motion = anim.live2d?.motionGroup?.trim();
	if (exp) {
		parts.push(`表情 ${formatExpressionLabel(exp, modelLabels)}`);
	}
	if (motion) {
		parts.push(
			`动作 ${formatMotionGroupLabel(motion, modelLabels)}${anim.live2d?.motionLoop ? "(循环)" : ""}`,
		);
	}
	if (anim.stageEffect && anim.stageEffect !== "none") {
		const found = STAGE_EFFECT_OPTIONS.find((o) => o.value === anim.stageEffect);
		parts.push(found ? found.label : anim.stageEffect);
	}
	if (anim.propOverlayIds && anim.propOverlayIds.length > 0) {
		parts.push(`贴纸 ×${anim.propOverlayIds.length}`);
	}
	return parts.length > 0 ? parts.join(" · ") : "Live2D 演出";
}

export interface Live2DPerformanceEditorFieldsProps {
	value: PetLive2DPerformanceSpec;
	onChange: (next: PetLive2DPerformanceSpec) => void;
	expressions?: readonly string[];
	motionGroups?: readonly string[];
	modelLabels?: Live2DModelLabels | null;
	disabled?: boolean;
}

export function Live2DPerformanceEditorFields({
	value,
	onChange,
	expressions = [],
	motionGroups = [],
	modelLabels,
	disabled = false,
}: Live2DPerformanceEditorFieldsProps) {
	const currentExp = value.expression ?? "";
	const currentMotion = value.motionGroup ?? "";
	const motionLoop = Boolean(value.motionLoop);

	const expOptions =
		currentExp && !expressions.includes(currentExp) ? [currentExp, ...expressions] : expressions;
	const motionOptions =
		currentMotion && !motionGroups.includes(currentMotion)
			? [currentMotion, ...motionGroups]
			: motionGroups;

	return (
		<div className="space-y-2.5 rounded-lg border border-current/15 p-2.5">
			<div className="flex items-center justify-between text-[11px] font-extrabold">
				<span>Live2D 演出参数</span>
				<span className="text-[10px] font-normal opacity-65">不隐藏本体 · 0 帧纯配置</span>
			</div>

			<div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
				<label className="space-y-1 text-[11px]">
					<span className="block font-bold">切换表情（可选）</span>
					<select
						disabled={disabled}
						value={currentExp}
						onChange={(e) =>
							onChange({
								...value,
								expression: e.target.value || undefined,
							})
						}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					>
						<option value="">不切换表情（保持当前）</option>
						{expOptions.map((exp) => {
							const label = formatExpressionLabel(exp, modelLabels);
							return (
								<option key={exp} value={exp}>
									{label !== exp ? `${label} (${exp})` : exp}
								</option>
							);
						})}
					</select>
				</label>

				<label className="space-y-1 text-[11px]">
					<span className="block font-bold">身体动作（可选）</span>
					<select
						disabled={disabled}
						value={currentMotion}
						onChange={(e) => {
							const nextMotion = e.target.value || undefined;
							onChange({
								...value,
								motionGroup: nextMotion,
								motionLoop: nextMotion ? motionLoop : false,
							});
						}}
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					>
						<option value="">不播放身体动作</option>
						{motionOptions.map((g) => {
							const label = formatMotionGroupLabel(g, modelLabels);
							return (
								<option key={g} value={g}>
									{label !== g ? `${label} (${g})` : g}
								</option>
							);
						})}
					</select>
				</label>
			</div>

			<div className="space-y-1 text-[11px]">
				<span className="block font-bold">动作播放模式</span>
				<div className="grid grid-cols-2 gap-1.5">
					<button
						type="button"
						disabled={disabled || !currentMotion}
						onClick={() => onChange({ ...value, motionLoop: false })}
						className={`rounded-md border px-2 py-1.5 text-[11px] font-bold transition ${
							!motionLoop
								? "border-amber-500 bg-amber-400/20"
								: "border-current/15 opacity-70 hover:opacity-100"
						} disabled:cursor-not-allowed disabled:opacity-40`}
					>
						单次播完恢复待机
					</button>
					<button
						type="button"
						disabled={disabled || !currentMotion}
						onClick={() => onChange({ ...value, motionLoop: true })}
						className={`rounded-md border px-2 py-1.5 text-[11px] font-bold transition ${
							motionLoop
								? "border-amber-500 bg-amber-400/20"
								: "border-current/15 opacity-70 hover:opacity-100"
						} disabled:cursor-not-allowed disabled:opacity-40`}
					>
						持续循环播放直到停止
					</button>
				</div>
				{!currentMotion && (
					<div className="text-[10px] opacity-60">选择「身体动作」后可切换单次或循环播放</div>
				)}
			</div>
		</div>
	);
}

export interface PerformanceAccompanimentFieldsProps {
	kind: "live2d_performance" | "pose_override";
	stageEffect: PetStageEffect;
	onStageEffectChange: (next: PetStageEffect) => void;
	propOverlayIds: readonly string[];
	onPropOverlayIdsChange: (next: string[]) => void;
	availablePropOverlays: readonly PetAnimationView[];
	mirrorOnMove?: boolean;
	onMirrorOnMoveChange?: (next: boolean) => void;
	disabled?: boolean;
}

export function PerformanceAccompanimentFields({
	kind,
	stageEffect,
	onStageEffectChange,
	propOverlayIds,
	onPropOverlayIdsChange,
	availablePropOverlays,
	mirrorOnMove = true,
	onMirrorOnMoveChange,
	disabled = false,
}: PerformanceAccompanimentFieldsProps) {
	const orphanPropIds = propOverlayIds.filter(
		(id) => !availablePropOverlays.some((prop) => prop.id === id),
	);
	const toggleProp = (id: string) => {
		if (propOverlayIds.includes(id)) {
			onPropOverlayIdsChange(propOverlayIds.filter((item) => item !== id));
			return;
		}
		if (propOverlayIds.length >= MAX_PERFORMANCE_PROP_OVERLAYS) {
			return;
		}
		onPropOverlayIdsChange([...propOverlayIds, id]);
	};

	return (
		<div className="space-y-2.5 rounded-lg border border-current/15 p-2.5">
			<div className="text-[11px] font-extrabold">伴随动效与贴纸</div>

			<div className="space-y-1 text-[11px]">
				<span className="block font-bold">舞台动效</span>
				<div className="grid grid-cols-2 gap-1 sm:grid-cols-4">
					{STAGE_EFFECT_OPTIONS.map((opt) => (
						<button
							key={opt.value}
							type="button"
							disabled={disabled}
							onClick={() => onStageEffectChange(opt.value)}
							className={`rounded-md border px-2 py-1 text-[11px] font-bold transition ${
								stageEffect === opt.value
									? "border-amber-500 bg-amber-400/20"
									: "border-current/15 opacity-75 hover:opacity-100"
							}`}
						>
							{opt.label}
						</button>
					))}
				</div>
			</div>

			<div className="space-y-1 text-[11px]">
				<div className="flex items-center justify-between">
					<span className="font-bold">绑定特效贴纸（可选）</span>
					<span className="font-mono text-[10px] opacity-65">
						{propOverlayIds.length}/{MAX_PERFORMANCE_PROP_OVERLAYS}
					</span>
				</div>
				{availablePropOverlays.length === 0 && orphanPropIds.length === 0 ? (
					<div className="text-[10px] opacity-60">暂无可用的「特效贴纸」，可先新建特效贴纸素材</div>
				) : (
					<div className="flex flex-wrap gap-1.5">
						{availablePropOverlays.map((prop) => {
							const selected = propOverlayIds.includes(prop.id);
							const limitReached =
								!selected && propOverlayIds.length >= MAX_PERFORMANCE_PROP_OVERLAYS;
							return (
								<button
									key={prop.id}
									type="button"
									disabled={disabled || limitReached}
									onClick={() => toggleProp(prop.id)}
									className={`rounded-full border px-2.5 py-0.5 text-[11px] font-bold transition ${
										selected
											? "border-sky-500 bg-sky-500/20 text-sky-900"
											: "border-current/20 opacity-75 hover:opacity-100"
									} disabled:cursor-not-allowed disabled:opacity-40`}
								>
									{selected ? "✓ " : "+ "}
									{prop.name}
								</button>
							);
						})}
						{orphanPropIds.map((orphanId) => (
							<button
								key={orphanId}
								type="button"
								disabled={disabled}
								onClick={() => toggleProp(orphanId)}
								title="该特效贴纸已删除，点击移除引用以释放配额"
								className="rounded-full border border-rose-500/50 bg-rose-500/15 px-2.5 py-0.5 text-[11px] font-bold text-rose-700 transition hover:bg-rose-500/25 disabled:cursor-not-allowed disabled:opacity-40"
							>
								× 已失效贴纸：{orphanId}
							</button>
						))}
					</div>
				)}
			</div>

			{kind === "pose_override" && onMirrorOnMoveChange && (
				<label className="flex cursor-pointer items-center gap-2 pt-0.5 text-[11px]">
					<input
						type="checkbox"
						disabled={disabled}
						checked={mirrorOnMove}
						onChange={(e) => onMirrorOnMoveChange(e.target.checked)}
						className="h-3.5 w-3.5 accent-amber-500"
					/>
					<span className="font-bold">移动/追鼠标时自动左右镜像与变速</span>
				</label>
			)}
		</div>
	);
}

export function AnimationPlacementSliders({
	placement,
	onChange,
}: {
	placement: PetAnimationPlacement;
	onChange: (next: PetAnimationPlacement) => void;
}) {
	return (
		<div className="grid gap-2 sm:grid-cols-2">
			<label className="space-y-1">
				<div className="flex justify-between font-mono text-[11px]">
					<span>左右位置</span>
					<span>{Math.round(placement.offsetX * 100)}%</span>
				</div>
				<input
					type="range"
					min={PET_ASSET_OFFSET_MIN}
					max={PET_ASSET_OFFSET_MAX}
					step={0.02}
					value={placement.offsetX}
					onChange={(e) => onChange({ ...placement, offsetX: Number(e.target.value) })}
					className="w-full accent-amber-500"
				/>
			</label>
			<label className="space-y-1">
				<div className="flex justify-between font-mono text-[11px]">
					<span>上下位置</span>
					<span>{Math.round(placement.offsetY * 100)}%</span>
				</div>
				<input
					type="range"
					min={PET_ASSET_OFFSET_MIN}
					max={PET_ASSET_OFFSET_MAX}
					step={0.02}
					value={placement.offsetY}
					onChange={(e) => onChange({ ...placement, offsetY: Number(e.target.value) })}
					className="w-full accent-amber-500"
				/>
			</label>
			<label className="space-y-1">
				<div className="flex justify-between font-mono text-[11px]">
					<span>大小缩放</span>
					<span>{placement.scale.toFixed(2)}x</span>
				</div>
				<input
					type="range"
					min={PET_ASSET_SCALE_MIN}
					max={PET_ASSET_SCALE_MAX}
					step={0.05}
					value={placement.scale}
					onChange={(e) => onChange({ ...placement, scale: Number(e.target.value) })}
					className="w-full accent-amber-500"
				/>
			</label>
			<label className="space-y-1">
				<div className="flex justify-between font-mono text-[11px]">
					<span>倾斜角度</span>
					<span>{Math.round(placement.rotation)}°</span>
				</div>
				<input
					type="range"
					min={PET_ASSET_ROTATION_MIN}
					max={PET_ASSET_ROTATION_MAX}
					step={1}
					value={placement.rotation}
					onChange={(e) => onChange({ ...placement, rotation: Number(e.target.value) })}
					className="w-full accent-amber-500"
				/>
			</label>
		</div>
	);
}

export function AnimationPlaybackFields({
	idPrefix,
	syncKeyPrefix,
	fps,
	fadeMs,
	motionStyle,
	onFpsCommit,
	onFadeMsCommit,
	onMotionStyleChange,
}: {
	idPrefix: string;
	syncKeyPrefix: string;
	fps: number;
	fadeMs: number;
	motionStyle: PetMotionStyle;
	onFpsCommit: (v: number) => void;
	onFadeMsCommit: (v: number) => void;
	onMotionStyleChange: (v: PetMotionStyle) => void;
}) {
	return (
		<div className="grid gap-2 sm:grid-cols-3">
			<div className="space-y-1">
				<label htmlFor={`${idPrefix}-fps`} className="block text-[11px] font-bold">
					播放速度（每秒帧数）
				</label>
				<NumericDraftInput
					id={`${idPrefix}-fps`}
					syncKey={`${syncKeyPrefix}:fps`}
					value={fps}
					min={PET_ANIMATION_FPS_MIN}
					max={PET_ANIMATION_FPS_MAX}
					integer={false}
					decimals={1}
					onCommit={onFpsCommit}
				/>
			</div>
			<div className="space-y-1">
				<label htmlFor={`${idPrefix}-fade`} className="block text-[11px] font-bold">
					切换过渡（毫秒）
				</label>
				<NumericDraftInput
					id={`${idPrefix}-fade`}
					syncKey={`${syncKeyPrefix}:fadeMs`}
					value={fadeMs}
					min={PET_ANIMATION_FADE_MIN}
					max={PET_ANIMATION_FADE_MAX}
					allowZero
					onCommit={onFadeMsCommit}
				/>
			</div>
			<label className="space-y-1">
				<span className="block text-[11px] font-bold">飘浮效果</span>
				<select
					value={motionStyle}
					onChange={(e) => onMotionStyleChange(e.target.value as PetMotionStyle)}
					className="w-full rounded-lg border border-current/20 bg-transparent px-2 py-1 text-xs focus:outline-none"
				>
					{ANIMATION_MOTION_STYLE_OPTIONS.map((opt) => (
						<option key={opt.value} value={opt.value}>
							{opt.label}
						</option>
					))}
				</select>
			</label>
		</div>
	);
}

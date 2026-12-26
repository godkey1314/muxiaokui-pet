import type { DSHModelReasoning } from "@muxiaokui/shared";
import { ToggleSwitch } from "./ToggleSwitch";
import {
	type ReasoningEffortRow,
	type ReasoningLevelConstraints,
	defaultOnReasoningEffort,
	initialReasoningEffortRows,
	nextReasoningEffortRow,
	reasoningLevelOptionsForRow,
} from "./modelReasoning";

const FIELD_CLASS =
	"w-full rounded-lg border border-[#5a3e2b]/22 bg-white px-2 py-1 text-[10.5px] text-[#3e291c] placeholder:text-[#9c826b] focus:border-[#c98722] focus:outline-none disabled:opacity-60";

const SELECT_CLASS =
	"w-full rounded-lg border border-[#5a3e2b]/24 bg-white px-2.5 py-1.5 text-[11px] text-[#3e291c] focus:border-[#c98722] focus:outline-none disabled:opacity-60";

interface ModelReasoningControlProps {
	reasoning: DSHModelReasoning;
	value: string;
	onChange: (value: string) => void;
	disabled?: boolean;
}

/**
 * Thinking control for one cloud model route. When the catalog offers off the user gets a
 * "思维链" switch, off by default, that reveals the catalog levels while on; a model whose catalog
 * cannot turn thinking off gets the plain level picker. Options come straight from the catalog.
 */
export function ModelReasoningControl({
	reasoning,
	value,
	onChange,
	disabled = false,
}: ModelReasoningControlProps) {
	const efforts = reasoning.efforts;
	if (efforts.length === 0) {
		return null;
	}
	const canToggle = efforts.some((effort) => effort.id === "off");
	const levelOptions = canToggle ? efforts.filter((effort) => effort.id !== "off") : efforts;
	const thinkingOn = value !== "" && value !== "off";
	const picker = (
		<select
			id="player-dsh-reasoning-effort"
			aria-label={canToggle ? "思维链档位" : undefined}
			value={value}
			disabled={disabled}
			onChange={(event) => onChange(event.target.value)}
			className={SELECT_CLASS}
		>
			{levelOptions.map((effort) => (
				<option key={effort.id} value={effort.id}>
					{effort.name || effort.id}
				</option>
			))}
		</select>
	);
	if (!canToggle) {
		return (
			<div className="space-y-1">
				<label
					htmlFor="player-dsh-reasoning-effort"
					className="block text-[11px] font-semibold text-[#5a3e2b]"
				>
					推理等级
				</label>
				{picker}
			</div>
		);
	}
	return (
		<div className="space-y-1">
			<div className="flex items-center justify-between gap-2">
				<span className="text-[11px] font-semibold text-[#5a3e2b]">思维链</span>
				<ToggleSwitch
					tone="cream"
					checked={thinkingOn}
					disabled={disabled || levelOptions.length === 0}
					title={levelOptions.length === 0 ? "模型目录未提供可开启的思考档位" : undefined}
					ariaLabel="思维链"
					onChange={(on) => onChange(on ? defaultOnReasoningEffort(reasoning) : "off")}
				/>
			</div>
			{thinkingOn && picker}
		</div>
	);
}

interface ModelReasoningEffortsEditorProps {
	rows: ReasoningEffortRow[] | null;
	constraints: ReasoningLevelConstraints;
	disabled?: boolean;
	onChange: (rows: ReasoningEffortRow[] | null) => void;
}

/**
 * Reasoning-level declaration editor for one model entry, matching the DSH settings model card:
 * a switch, one row per offered level pairing the level with the wire value sent to the provider,
 * and an add button. Off leaves the wire value blank; level-only protocols lock the wire value.
 */
export function ModelReasoningEffortsEditor({
	rows,
	constraints,
	disabled = false,
	onChange,
}: ModelReasoningEffortsEditorProps) {
	const enabled = rows !== null;
	const list = rows ?? [];
	const usedLevels = new Set(list.map((row) => row.level));
	const canAddRow = constraints.levels.some((level) => !usedLevels.has(level));

	const updateRow = (index: number, next: ReasoningEffortRow) => {
		onChange(list.map((existing, at) => (at === index ? next : existing)));
	};
	const changeLevel = (index: number, level: string) => {
		const current = list[index];
		if (!current) {
			return;
		}
		// Keep a custom wire spelling when only the level moved, mirroring the DSH editor.
		const keepWire =
			!constraints.levelsOnly &&
			current.wire.trim().length > 0 &&
			current.wire.trim() !== current.level &&
			current.level !== "off" &&
			level !== "off";
		updateRow(index, {
			...current,
			level,
			wire: keepWire ? current.wire : level === "off" ? "" : level,
		});
	};
	const removeRow = (index: number) => {
		onChange(list.filter((_, at) => at !== index));
	};

	return (
		<div className="space-y-1.5 rounded-xl border border-[#5a3e2b]/14 bg-[#fffdf8]/70 px-2.5 py-2">
			<div className="flex items-center justify-between gap-2">
				<span className="text-[10.5px] font-semibold text-[#5a3e2b]">推理等级（模型配置）</span>
				<ToggleSwitch
					tone="cream"
					checked={enabled}
					disabled={disabled}
					ariaLabel="启用推理等级"
					onChange={(on) => {
						if (!on) {
							onChange(null);
							return;
						}
						onChange(initialReasoningEffortRows(constraints.levels));
					}}
				/>
			</div>
			{enabled && (
				<>
					{list.map((row, index) => (
						<div key={row.id ?? row.level} className="flex items-center gap-1.5">
							<select
								aria-label={`档位 ${index + 1}`}
								value={row.level}
								disabled={disabled}
								onChange={(event) => changeLevel(index, event.target.value)}
								className={`${FIELD_CLASS} w-[34%] shrink-0`}
							>
								{reasoningLevelOptionsForRow(list, index, constraints.levels).map((level) => (
									<option key={level} value={level}>
										{level}
									</option>
								))}
							</select>
							<input
								type="text"
								aria-label={`API 参数值 ${index + 1}`}
								value={row.wire}
								disabled={disabled || constraints.levelsOnly || row.level === "off"}
								placeholder={row.level === "off" ? "关闭思考" : row.level}
								onChange={(event) =>
									updateRow(index, { ...row, level: row.level, wire: event.target.value })
								}
								className={FIELD_CLASS}
							/>
							<button
								type="button"
								aria-label={`删除档位 ${index + 1}`}
								disabled={disabled}
								onClick={() => removeRow(index)}
								className="shrink-0 rounded-md px-1.5 py-0.5 text-[12px] text-[#a52b20] hover:bg-[#a52b20]/10 disabled:opacity-45"
							>
								×
							</button>
						</div>
					))}
					<button
						type="button"
						disabled={disabled || !canAddRow}
						onClick={() => {
							const nextRow = nextReasoningEffortRow(list, constraints.levels);
							if (nextRow) {
								onChange([...list, nextRow]);
							}
						}}
						className="text-[10.5px] font-semibold text-[#944f08] hover:underline disabled:opacity-45"
					>
						+ 添加档位
					</button>
					<p className="text-[10px] leading-relaxed text-[#7b5d47]">
						API 参数值会写入请求的推理强度字段（如 OpenAI 的 reasoning_effort），默认与档位同名。
					</p>
				</>
			)}
		</div>
	);
}

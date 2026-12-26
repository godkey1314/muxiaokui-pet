import type {
	BundlePreviewBinding,
	BundlePreviewEntry,
	BundlePreviewResponse,
	BundlePreviewStatus,
	BundleSelection,
} from "@muxiaokui/shared";
import type { ReactNode } from "react";
import { ZineStamp, type ZineTone } from "./ZineUI";
import {
	type SelectionListField,
	bindingKeyOf,
	hasSelected,
	lineKeyOf,
} from "./bundleImportSelection";

function statusBadge(status: BundlePreviewStatus): { label: string; tone: ZineTone } {
	return status === "new" ? { label: "新增", tone: "primary" } : { label: "变更", tone: "warning" };
}

function displayName(label: string, id: string): string {
	return label && label !== id ? `${label}（${id}）` : id || label || "未命名";
}

export function InfoNote({
	tone = "info",
	children,
}: {
	tone?: "info" | "warning";
	children: ReactNode;
}) {
	const isWarn = tone === "warning";
	return (
		<div
			className="rounded-lg px-2.5 py-2 text-[11px] leading-relaxed"
			style={{
				background: isWarn ? "var(--color-warning-light)" : "var(--color-info-light)",
				color: isWarn ? "var(--color-warning-text)" : "var(--color-info-text)",
				border: `1px solid ${isWarn ? "var(--color-amber-400)" : "var(--color-info)"}`,
			}}
		>
			{children}
		</div>
	);
}

function CheckRow(props: {
	checked: boolean;
	disabled?: boolean;
	label: string;
	hint?: string;
	badge?: { label: string; tone: ZineTone };
	onToggle: (checked: boolean) => void;
}) {
	return (
		<label
			className={`flex items-start gap-2 rounded-lg px-2 py-1 ${
				props.disabled ? "opacity-60" : "cursor-pointer hover:bg-black/5"
			}`}
		>
			<input
				type="checkbox"
				className="mt-0.5"
				checked={props.checked}
				disabled={props.disabled}
				onChange={(e) => props.onToggle(e.target.checked)}
			/>
			<span className="min-w-0 flex-1">
				<span className="flex flex-wrap items-center gap-1.5">
					<span className="break-all font-semibold">{props.label}</span>
					{props.badge && <ZineStamp label={props.badge.label} tone={props.badge.tone} />}
				</span>
				{props.hint && <span className="block text-[10.5px] opacity-70">{props.hint}</span>}
			</span>
		</label>
	);
}

function PreviewSection({
	title,
	subtitle,
	children,
}: {
	title: string;
	subtitle?: string;
	children: ReactNode;
}) {
	return (
		<section className="space-y-1.5 rounded-xl border border-current/15 p-2.5">
			<div className="flex flex-wrap items-baseline gap-2">
				<span className="text-[12px] font-extrabold">{title}</span>
				{subtitle && <span className="font-mono text-[10.5px] opacity-65">{subtitle}</span>}
			</div>
			{children}
		</section>
	);
}

function EntryList(props: {
	title: string;
	entries?: BundlePreviewEntry[];
	field: SelectionListField;
	selection: BundleSelection;
	onToggle: (field: SelectionListField, id: string, checked: boolean) => void;
}) {
	const entries = props.entries ?? [];
	if (entries.length === 0) {
		return null;
	}
	return (
		<div className="space-y-0.5">
			<div className="px-2 text-[11px] font-bold opacity-80">
				{props.title}（{entries.length}）
			</div>
			{entries.map((e) => (
				<CheckRow
					key={e.id}
					checked={hasSelected(props.selection, props.field, e.id)}
					label={displayName(e.label, e.id)}
					badge={statusBadge(e.status)}
					onToggle={(checked) => props.onToggle(props.field, e.id, checked)}
				/>
			))}
		</div>
	);
}

function BindingList(props: {
	bindings?: BundlePreviewBinding[];
	selection: BundleSelection;
	onToggle: (field: SelectionListField, id: string, checked: boolean) => void;
}) {
	const bindings = props.bindings ?? [];
	if (bindings.length === 0) {
		return null;
	}
	return (
		<div className="space-y-0.5">
			<div className="px-2 text-[11px] font-bold opacity-80">
				小游戏陪玩绑定（{bindings.length}）
			</div>
			<div className="px-2 text-[10px] opacity-65">
				应用时会按本机实际状态复核引用：若取消勾选被引用的规则/演出/语音槽位，缺少引用的绑定将被自动跳过并在导入结果中提示。
			</div>
			{bindings.map((b) => {
				const key = bindingKeyOf(b);
				const missing = b.missingRefs ?? [];
				return (
					<CheckRow
						key={key}
						checked={missing.length === 0 && hasSelected(props.selection, "bindings", key)}
						disabled={missing.length > 0}
						label={`${b.gameId} / ${b.eventKey} · ${b.mode}`}
						badge={missing.length > 0 ? { label: "跳过", tone: "danger" } : statusBadge(b.status)}
						hint={missing.length > 0 ? `缺少引用：${missing.join("、")}，本次不会应用` : undefined}
						onToggle={(checked) => props.onToggle("bindings", key, checked)}
					/>
				);
			})}
		</div>
	);
}

export function BundleOverwriteSummary({ preview }: { preview: BundlePreviewResponse }) {
	const targets: string[] = [];
	if (preview.live2d) {
		const lp = preview.live2d;
		const suffix = lp.builtin
			? "（内置模型受保护，将作为新的自定义形象导入）"
			: lp.exists
				? "（同名整体覆盖）"
				: "（新建）";
		targets.push(`Live2D 形象「${lp.name || lp.id}」${suffix}`);
	}
	if (preview.voicePack) {
		targets.push(
			`语音包「${preview.voicePack.name || preview.voicePack.id}」${preview.voicePack.exists ? "（同名整体覆盖）" : "（新建）"}`,
		);
	}
	for (const mg of preview.minigames ?? []) {
		targets.push(
			`小游戏「${mg.name}」${mg.exists ? "（同名覆盖，保留换肤与匹配绑定）" : "（新增安装）"}`,
		);
	}
	if (preview.persona) {
		targets.push(
			`DSH 角色卡「${preview.persona.name}」${preview.persona.exists ? "（同名覆盖写入）" : "（新增）"}`,
		);
	}
	if (preview.plugins?.fishMemory?.changed) {
		targets.push("DSH 插件配置（记忆模式、人称与调参）");
	}
	return (
		<div className="space-y-1.5 rounded-xl border border-rose-500/35 bg-rose-500/5 p-3">
			<div className="font-extrabold" style={{ color: "var(--color-danger-text)" }}>
				强制覆盖更新范围
			</div>
			<div className="text-[11px] leading-relaxed">
				包含：{targets.join("、") || "包内未识别到可导入模块"}
			</div>
			<ul className="list-disc space-y-0.5 pl-4 text-[11px] leading-relaxed opacity-85">
				<li>
					同 ID 的 Live2D
					形象与语音包会被整体覆盖，本机该模块独有的物品、演出、规则、台词与绑定将被替换或移除；
				</li>
				<li>同名小游戏会整包覆盖，但保留自定义换肤、图标、文案与事件 key 仍匹配的陪玩绑定；</li>
				<li>DSH 角色卡同名覆盖写入；本机不存在的模块按新建导入。</li>
				<li>插件配置仅覆盖包内出现的字段，本机会话开关、工作区称呼与记忆内容保留。</li>
			</ul>
		</div>
	);
}

export interface BundleImportIncrementalSectionsProps {
	preview: BundlePreviewResponse;
	selection: BundleSelection;
	onToggleList: (field: SelectionListField, id: string, checked: boolean) => void;
	onToggleFlag: (key: "model" | "persona" | "plugins", checked: boolean) => void;
}

export function BundleImportIncrementalSections({
	preview,
	selection,
	onToggleList,
	onToggleFlag,
}: BundleImportIncrementalSectionsProps) {
	const lp = preview.live2d;
	const vp = preview.voicePack;
	const lineCount =
		(lp?.items?.length ?? 0) +
		(lp?.animations?.length ?? 0) +
		(lp?.rules?.length ?? 0) +
		(lp?.stateVars?.length ?? 0) +
		(lp?.itemCategories?.length ?? 0) +
		(lp?.bindings?.length ?? 0);
	const live2dUnchanged = !lp?.modelChanged && lineCount === 0;
	const voiceUnchanged =
		(vp?.groups?.length ?? 0) + (vp?.slots?.length ?? 0) + (vp?.lines?.length ?? 0) === 0;
	const minigames = preview.minigames ?? [];
	const fishMemory = preview.plugins?.fishMemory;
	return (
		<div className="space-y-2.5">
			{lp && (
				<PreviewSection
					title={`Live2D 形象「${lp.name || lp.id || "未命名"}」`}
					subtitle={lp.id ? `ID：${lp.id}` : undefined}
				>
					{!lp.exists ? (
						<InfoNote>
							本机尚无该形象，将完整新建模型与专属物品、人物演出、玩法状态、交互规则及小游戏绑定（无需逐项勾选）。
						</InfoNote>
					) : (
						<>
							{lp.modelChanged ? (
								<CheckRow
									checked={Boolean(selection.model)}
									label="更新 Live2D 模型文件与构图参数/标签（model/、display.json、labels.json）"
									badge={{ label: "变更", tone: "warning" }}
									onToggle={(c) => onToggleFlag("model", c)}
								/>
							) : (
								<div className="px-2 text-[10.5px] opacity-65">
									Live2D 模型文件与构图/标签无变更
								</div>
							)}
							<EntryList
								title="专属物品"
								entries={lp.items}
								field="items"
								selection={selection}
								onToggle={onToggleList}
							/>
							<EntryList
								title="人物演出"
								entries={lp.animations}
								field="animations"
								selection={selection}
								onToggle={onToggleList}
							/>
							<EntryList
								title="交互规则"
								entries={lp.rules}
								field="rules"
								selection={selection}
								onToggle={onToggleList}
							/>
							<EntryList
								title="玩法状态"
								entries={lp.stateVars}
								field="stateVars"
								selection={selection}
								onToggle={onToggleList}
							/>
							<EntryList
								title="物品分类"
								entries={lp.itemCategories}
								field="itemCategories"
								selection={selection}
								onToggle={onToggleList}
							/>
							<BindingList bindings={lp.bindings} selection={selection} onToggle={onToggleList} />
							{live2dUnchanged && <InfoNote>本机该形象已是最新，没有新增或变更项。</InfoNote>}
						</>
					)}
				</PreviewSection>
			)}

			{vp && (
				<PreviewSection
					title={`语音包「${vp.name || vp.id || "未命名"}」`}
					subtitle={vp.id ? `ID：${vp.id}` : undefined}
				>
					{!vp.exists ? (
						<InfoNote>
							本机尚无同 ID
							的私有语音包，将新建语音包并导入全部场景分组、槽位与台词音频（无需逐项勾选）。
						</InfoNote>
					) : (
						<>
							<EntryList
								title="场景分组"
								entries={vp.groups}
								field="voiceGroups"
								selection={selection}
								onToggle={onToggleList}
							/>
							<EntryList
								title="台词槽位"
								entries={(vp.slots ?? []).map((s) => ({
									id: s.slot,
									label: s.label,
									status: s.status,
								}))}
								field="voiceSlots"
								selection={selection}
								onToggle={onToggleList}
							/>
							{(vp.lines ?? []).length > 0 && (
								<div className="space-y-0.5">
									<div className="px-2 text-[11px] font-bold opacity-80">
										台词（{(vp.lines ?? []).length}）
									</div>
									{(vp.lines ?? []).map((ln) => {
										const key = lineKeyOf(ln.slotId, ln.lineId);
										return (
											<CheckRow
												key={key}
												checked={hasSelected(selection, "voiceLines", key)}
												label={`${ln.slotId} / ${ln.lineId}：${ln.text || "（空台词）"}`}
												badge={statusBadge(ln.status)}
												onToggle={(c) => onToggleList("voiceLines", key, c)}
											/>
										);
									})}
								</div>
							)}
							{voiceUnchanged && <InfoNote>本机该语音包已是最新，没有新增或变更项。</InfoNote>}
						</>
					)}
				</PreviewSection>
			)}

			{minigames.length > 0 && (
				<PreviewSection title="小游戏本体（minigames/）">
					<InfoNote>
						小游戏按整包处理：新增即安装；同名则整包覆盖（保留自定义换肤、图标、文案与事件 key
						仍匹配的陪玩绑定）。
					</InfoNote>
					{minigames.map((mg) => {
						const upToDate = mg.exists && !mg.changed;
						const badge = upToDate
							? { label: "已是最新", tone: "info" as const }
							: mg.exists
								? { label: "同名覆盖更新", tone: "warning" as const }
								: { label: "新增安装", tone: "primary" as const };
						return (
							<CheckRow
								key={mg.id}
								checked={!upToDate && hasSelected(selection, "minigames", mg.id)}
								disabled={upToDate}
								label={displayName(mg.name, mg.id)}
								hint={`v${mg.version} · ${mg.eventCount} 个陪玩事件`}
								badge={badge}
								onToggle={(c) => onToggleList("minigames", mg.id, c)}
							/>
						);
					})}
				</PreviewSection>
			)}

			{preview.persona && (
				<PreviewSection title="DSH 角色卡（dsh-persona/）">
					<CheckRow
						checked={Boolean(selection.persona)}
						label={`DSH 角色卡「${preview.persona.name}」`}
						badge={
							preview.persona.exists
								? { label: "覆盖同名角色卡", tone: "warning" }
								: { label: "新增", tone: "primary" }
						}
						hint={preview.persona.exists ? "本机已存在同名角色卡，勾选后将覆盖写入" : undefined}
						onToggle={(c) => onToggleFlag("persona", c)}
					/>
				</PreviewSection>
			)}

			{fishMemory && (
				<PreviewSection title="DSH 插件配置（dsh-plugins/）">
					<CheckRow
						checked={Boolean(selection.plugins)}
						disabled={!fishMemory.changed}
						label="DSH 记忆插件配置（记忆模式、人称与调参）"
						badge={
							fishMemory.changed
								? { label: "变更", tone: "warning" }
								: { label: "已是最新", tone: "info" }
						}
						hint={
							fishMemory.changed
								? "仅覆盖包内出现的配置项，本机会话开关、工作区称呼与记忆内容保留"
								: "本机插件配置已是最新，没有需要应用的变更"
						}
						onToggle={(c) => onToggleFlag("plugins", c)}
					/>
				</PreviewSection>
			)}

			{!lp && !vp && minigames.length === 0 && !preview.persona && !fishMemory && (
				<InfoNote>压缩包内未识别到可导入的模块。</InfoNote>
			)}
		</div>
	);
}

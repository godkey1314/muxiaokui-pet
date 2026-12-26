import {
	type ModelSlot,
	RUNTIME_IDS,
	type RuntimeComponentId,
	type SlotRecommendation,
} from "@muxiaokui/shared";

export function slotDisplayName(slot: ModelSlot): string {
	switch (slot) {
		case "llm":
			return "本地对话模型";
		case "stt":
			return "语音识别";
		case "tts":
			return "声音播报与配音";
	}
}

export function formatModeLabel(mode: string): string {
	switch (mode) {
		case "local":
			return "本机运行";
		case "api":
			return "云端服务";
		default:
			return "暂未开启";
	}
}

export function formatMemoryMb(mb: number): string {
	if (!Number.isFinite(mb) || mb <= 0) {
		return "0 MB";
	}
	if (mb < 1024) {
		return `${Math.round(mb)} MB`;
	}
	return `${(mb / 1024).toFixed(2)} GB`;
}

interface FriendlyRuntimeComponent {
	name: string;
	purpose: string;
}

const FRIENDLY_RUNTIME_COMPONENTS = {
	[RUNTIME_IDS.node]: { name: "对话基础组件", purpose: "保障聊天与日常陪伴服务稳定运行" },
	[RUNTIME_IDS.dsh]: { name: "记忆与对话核心", purpose: "管理角色性格、长期记忆与聊天调度" },
	[RUNTIME_IDS.uv]: { name: "声音环境管家", purpose: "自动维护本地声音引擎所需环境" },
	[RUNTIME_IDS.python]: { name: "声音引擎环境", purpose: "支撑本地语音识别与配音生成" },
	[RUNTIME_IDS.ffmpeg]: {
		name: "音频整理工具",
		purpose: "自动把上传的配音与音色整理成标准格式",
	},
	[RUNTIME_IDS.llama]: { name: "本地对话引擎", purpose: "在本机显卡上离线运行对话模型" },
	[RUNTIME_IDS.smartTurn]: {
		name: "自然停顿识别",
		purpose: "语音通话时判断你有没有说完（不占显存）",
	},
	[RUNTIME_IDS.voiceSttEnv]: {
		name: "语音识别环境",
		purpose: "为本机语音识别与语音通话提供轻量 CPU 运行环境（不依赖显卡）",
	},
	[RUNTIME_IDS.voiceTtsEnv]: {
		name: "语音合成环境",
		purpose: "为本机语音播报与配音提供显卡加速的推理运行环境",
	},
} satisfies Record<RuntimeComponentId, FriendlyRuntimeComponent>;

export function formatFriendlyRuntimeComponent(
	id: string,
	fallbackName: string,
	fallbackPurpose: string,
): FriendlyRuntimeComponent {
	if (Object.hasOwn(FRIENDLY_RUNTIME_COMPONENTS, id)) {
		return FRIENDLY_RUNTIME_COMPONENTS[id as RuntimeComponentId];
	}
	return { name: fallbackName, purpose: fallbackPurpose };
}

export function formatFriendlyRecommendation(rec: SlotRecommendation): {
	title: string;
	modeLabel: string;
	scheme: string;
	reason: string;
} {
	const title = slotDisplayName(rec.slot);
	const modeLabel = formatModeLabel(rec.mode);
	if (rec.slot === "stt") {
		return {
			title,
			modeLabel,
			scheme: "本机轻量语音识别",
			reason: "无需独显也能很快听清说话内容，反应快且不占显卡显存。",
		};
	}
	if (rec.slot === "tts") {
		if (rec.mode === "local") {
			return {
				title,
				modeLabel,
				scheme: "本机专属音色播报",
				reason: "检测到独立显卡，可在本地流畅朗读并支持角色专属音色。",
			};
		}
		return {
			title,
			modeLabel,
			scheme: "云端声音服务",
			reason: "当前电脑缺少独立显卡，推荐连接云端声音服务获得更流畅的播报体验。",
		};
	}
	if (rec.mode === "local") {
		if (rec.engine.includes("35B")) {
			return {
				title,
				modeLabel,
				scheme: "本地高阶对话模型",
				reason: "显存非常充裕，可流畅运行更大尺寸的离线对话模型。",
			};
		}
		if (rec.engine.includes("9B")) {
			return {
				title,
				modeLabel,
				scheme: "本地主力对话模型（均衡推荐）",
				reason: "显存充裕，推荐均衡档本地模型，同时开启声音播报也很稳。",
			};
		}
		return {
			title,
			modeLabel,
			scheme: "本地轻量对话模型",
			reason: "推荐轻快省显存档位，能给本地声音播报留出充裕空间。",
		};
	}
	return {
		title,
		modeLabel,
		scheme: "云端对话服务（推荐）",
		reason: "当前未检测到独立显卡，建议在桌宠「模型配置」中绑定云端对话服务。",
	};
}

export function resolvePlayerUrl(): string {
	if (typeof window !== "undefined" && window.location.port === "5174") {
		return `${window.location.protocol}//${window.location.hostname}:5173/`;
	}
	return "/";
}

export function formatFileSize(bytes?: number): string {
	if (bytes == null || !Number.isFinite(bytes) || bytes <= 0) {
		return "0 B";
	}
	if (bytes < 1024) {
		return `${Math.round(bytes)} B`;
	}
	const kb = bytes / 1024;
	if (kb < 1024) {
		return `${kb.toFixed(1)} KB`;
	}
	const mb = kb / 1024;
	if (mb < 1024) {
		return `${mb.toFixed(2)} MB`;
	}
	return `${(mb / 1024).toFixed(2)} GB`;
}

export function formatMediaDuration(seconds?: number): string {
	if (seconds == null || !Number.isFinite(seconds) || seconds <= 0) {
		return "—";
	}
	const roundedTenths = Math.round(seconds * 10);
	if (roundedTenths < 600) {
		return `${(roundedTenths / 10).toFixed(1)} 秒`;
	}
	const mins = Math.floor(roundedTenths / 600);
	const rem = (roundedTenths % 600) / 10;
	return `${mins} 分 ${rem.toFixed(1)} 秒`;
}

export function formatClockTime(timestampMs: number): string {
	if (!Number.isFinite(timestampMs) || timestampMs <= 0) {
		return "—";
	}
	const d = new Date(timestampMs);
	const hh = String(d.getHours()).padStart(2, "0");
	const mm = String(d.getMinutes()).padStart(2, "0");
	const ss = String(d.getSeconds()).padStart(2, "0");
	return `${hh}:${mm}:${ss}`;
}

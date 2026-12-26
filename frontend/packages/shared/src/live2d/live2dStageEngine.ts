import type { Cubism4InternalModel, Live2DModel } from "pixi-live2d-display-lipsyncpatch/cubism4";
import { Live2DMotionLoopController } from "../live2dMotionLoop.ts";
import type { Live2DHeadTransform } from "../petAssets.ts";
import type { Live2DDisplayConfig } from "../protocol.ts";
import {
	type GlobalWithCubism,
	destroyLive2DModelSafe,
	sharedTextureRefs,
} from "./cubismModelSupport.ts";
import {
	type Live2DGazeSource,
	type Live2DLoadedMetadata,
	type Live2DModelSource,
	type Live2DStageStatus,
	measureUntransformedClientRect,
} from "./hitRectsAndDom.ts";
import { LipSyncSmoother, hasHeadTransformChanged } from "./lipSyncAndBreath.ts";
import { MountedCubismSession } from "./mountedCubismSession.ts";
import { PixiStageViewportHost } from "./pixiStageHost.ts";
import {
	DEFAULT_LIVE2D_DISPLAY,
	type Live2DClientRect,
	type Live2DVisibleFraction,
	clamp,
	computeLive2DLayout,
	computeModelHitRect,
	computeModelVisualRect,
	normalizeLive2DDisplay,
} from "./stageGeometry.ts";

export interface Live2DStageEngineOptions {
	pointerTracking?: boolean;
	gazeSource?: Live2DGazeSource;
	fillRatio?: number;
	referenceStageSize?: { width: number; height: number };
	onStatusChange?: (status: Live2DStageStatus) => void;
	onMetadata?: (meta: Live2DLoadedMetadata) => void;
	onFrameTransform?: (transform: Live2DHeadTransform | null) => void;
	onLayoutChange?: (bounds: Live2DClientRect | null) => void;
	onMotionFinish?: (group: string | null) => void;
}

export class Live2DStageEngine {
	private readonly container: HTMLElement;
	private readonly fillRatio: number;
	private readonly referenceStageSize: { width: number; height: number } | null;
	private readonly onStatusChange?: (status: Live2DStageStatus) => void;
	private readonly onMetadata?: (meta: Live2DLoadedMetadata) => void;
	private readonly onFrameTransform?: (transform: Live2DHeadTransform | null) => void;
	private readonly onLayoutChange?: (bounds: Live2DClientRect | null) => void;
	private readonly onMotionFinish?: (group: string | null) => void;
	private readonly smoother = new LipSyncSmoother();
	private readonly motionLoop = new Live2DMotionLoopController();
	private readonly session = new MountedCubismSession();
	private readonly viewportHost: PixiStageViewportHost;

	private lastSource: Live2DModelSource | null = null;
	private display: Live2DDisplayConfig = { ...DEFAULT_LIVE2D_DISPLAY };
	private layoutBox = { centerX: 0, centerY: 0, headWidth: 0, headHeight: 0 };
	private lastEmittedHeadTransform: Live2DHeadTransform | null = null;
	private manualMouthOpen: number | null = null;
	private pointerTracking: boolean;
	private readonly gazeSource: Live2DGazeSource;
	private loadSeq = 0;
	private disposed = false;

	private status: Live2DStageStatus = {
		phase: "idle",
		modelId: null,
		error: null,
	};

	constructor(container: HTMLElement, options: Live2DStageEngineOptions = {}) {
		this.container = container;
		this.fillRatio = options.fillRatio ?? 0.9;
		this.referenceStageSize =
			options.referenceStageSize &&
			Number.isFinite(options.referenceStageSize.width) &&
			Number.isFinite(options.referenceStageSize.height) &&
			options.referenceStageSize.width > 0 &&
			options.referenceStageSize.height > 0
				? {
						width: options.referenceStageSize.width,
						height: options.referenceStageSize.height,
					}
				: null;
		this.gazeSource = options.gazeSource ?? (options.pointerTracking === false ? "none" : "dom");
		this.pointerTracking = this.gazeSource !== "none" && (options.pointerTracking ?? true);
		this.onStatusChange = options.onStatusChange;
		this.onMetadata = options.onMetadata;
		this.onFrameTransform = options.onFrameTransform;
		this.onLayoutChange = options.onLayoutChange;
		this.onMotionFinish = options.onMotionFinish;
		this.viewportHost = new PixiStageViewportHost(container, {
			onResizeLayout: () => this.applyLayout(),
			onTickerUpdate: (dtMs) => this.session.getModel()?.update(dtMs),
			onPostRenderTick: () => {
				if (this.session.getModel()) {
					this.emitFrameTransformIfNeeded();
				}
			},
			onContextLost: () => {
				this.clearFrameTransform();
				this.emitStatus({
					phase: "error",
					modelId: this.status.modelId,
					error: "WebGL 渲染上下文已丢失，请刷新页面恢复 Live2D 画面",
				});
			},
			onContextRestored: () => {
				if (this.lastSource) {
					void this.reload();
				}
			},
		});

		if (this.gazeSource === "dom") {
			if (typeof window !== "undefined") {
				window.addEventListener("pointermove", this.handlePointerMove, { passive: true });
				window.addEventListener("blur", this.handlePointerReset);
			}
			if (typeof document !== "undefined") {
				document.addEventListener("mouseleave", this.handlePointerReset);
			}
		}
	}

	getStatus(): Live2DStageStatus {
		return { ...this.status };
	}

	getMetadata(): Live2DLoadedMetadata | null {
		return this.session.getMetadata();
	}

	isIdleMotionGroup(group: string): boolean {
		return this.session.isIdleGroup(group);
	}

	getActiveMotionGroup(): string | null {
		return this.session.getActiveMotionGroup();
	}

	hasExpression(name: string): boolean {
		return this.session.hasExpression(name);
	}

	hasMotionGroup(group: string): boolean {
		return this.session.hasMotionGroup(group);
	}

	async reload(): Promise<void> {
		if (this.disposed || !this.lastSource) {
			return;
		}
		await this.load({
			...this.lastSource,
			display: { ...this.display },
		});
	}

	async load(source: Live2DModelSource): Promise<void> {
		if (this.disposed) {
			return;
		}
		const seq = ++this.loadSeq;
		const modelId = source.id ?? null;
		this.lastSource = {
			id: source.id,
			modelUrl: source.modelUrl,
			display: source.display ? { ...source.display } : undefined,
			lipSyncParams: source.lipSyncParams ? [...source.lipSyncParams] : undefined,
		};
		this.display = normalizeLive2DDisplay(source.display);
		this.emitStatus({ phase: "loading", modelId, error: null });

		if (typeof (globalThis as GlobalWithCubism).Live2DCubismCore === "undefined") {
			this.emitStatus({
				phase: "error",
				modelId,
				error: "未检测到 Live2D Cubism Core 运行时（live2dcubismcore.min.js），请刷新页面重试",
			});
			return;
		}

		this.detachCurrentModel();

		let trackedInflight = false;
		try {
			const [pixiMod, cubismMod] = await Promise.all([
				import("pixi.js"),
				import("pixi-live2d-display-lipsyncpatch/cubism4"),
			]);
			if (this.disposed || seq !== this.loadSeq) {
				return;
			}
			cubismMod.config.logLevel = cubismMod.config.LOG_LEVEL_ERROR;

			const app = this.viewportHost.ensureApplication(pixiMod);
			if (!app) {
				throw new Error("无法初始化 WebGL 渲染画布，请检查浏览器硬件加速设置");
			}

			sharedTextureRefs.beginLoad(source.modelUrl);
			trackedInflight = true;

			const loaded = (await cubismMod.Live2DModel.from(source.modelUrl, {
				autoUpdate: false,
				autoHitTest: false,
				autoFocus: false,
			})) as Live2DModel<Cubism4InternalModel>;

			sharedTextureRefs.endLoad(source.modelUrl);
			trackedInflight = false;

			if (this.disposed || seq !== this.loadSeq) {
				destroyLive2DModelSafe(loaded, sharedTextureRefs.canDestroyTextures(source.modelUrl));
				return;
			}

			this.detachCurrentModel();
			const meta = this.session.mount({
				loaded,
				source,
				cubismMod,
				stage: app.stage,
				smoother: this.smoother,
				motionLoop: this.motionLoop,
				getManualMouthOpen: () => this.manualMouthOpen,
				getDeltaMs: () => this.viewportHost.getDeltaMs(),
				isDisposed: () => this.disposed,
				onMotionFinish: this.onMotionFinish,
			});
			this.applyLayout();
			this.onMetadata?.(meta);
			this.emitStatus({ phase: "ready", modelId, error: null });
		} catch (err) {
			if (trackedInflight) {
				sharedTextureRefs.endLoad(source.modelUrl);
			}
			if (this.disposed || seq !== this.loadSeq) {
				return;
			}
			const message = err instanceof Error && err.message ? err.message : "Live2D 模型加载失败";
			this.emitStatus({ phase: "error", modelId, error: message });
		}
	}

	setDisplay(display: Partial<Live2DDisplayConfig>): void {
		this.display = normalizeLive2DDisplay(display);
		this.applyLayout();
	}

	setTargetRms(rms: number): void {
		this.smoother.setTargetRms(rms);
	}

	setManualMouthOpen(value: number | null): void {
		this.manualMouthOpen = value === null ? null : Number.isFinite(value) ? clamp(value, 0, 1) : 0;
	}

	setPointerTracking(enabled: boolean): void {
		this.pointerTracking = enabled;
		if (!enabled) {
			this.session.resetFocus();
		}
	}

	setExternalLookAt(normX: number, normY: number): void {
		if (!this.disposed && this.pointerTracking) {
			this.session.focusNormalized(normX, normY);
		}
	}

	getVisibleFraction(): Live2DVisibleFraction {
		return this.session.getVisibleFraction();
	}

	getModelCanvasSize(): { width: number; height: number } | null {
		return this.session.getModelCanvasSize();
	}

	getModelVisualBounds(): Live2DClientRect | null {
		return this.computeContainerModelBounds(computeModelVisualRect);
	}

	getModelClientBounds(): Live2DClientRect | null {
		return this.computeContainerModelBounds(computeModelHitRect);
	}

	isClientPointOnModel(clientX: number, clientY: number): boolean {
		const hit = !this.disposed && this.session.getModel() ? this.getModelClientBounds() : null;
		return (
			hit !== null &&
			clientX >= hit.x &&
			clientX <= hit.x + hit.w &&
			clientY >= hit.y &&
			clientY <= hit.y + hit.h
		);
	}

	async playExpression(name: string | null): Promise<boolean> {
		return this.disposed ? false : this.session.playExpression(name);
	}

	stopMotionLoop(options?: { stopActive?: boolean }): void {
		this.motionLoop.stop();
		if (options?.stopActive) {
			this.session.stopActiveMotion(this.disposed);
		}
	}

	isMotionLooping(): boolean {
		return this.motionLoop.isLooping();
	}

	async playMotion(group: string, index?: number, options?: { loop?: boolean }): Promise<boolean> {
		return this.session.playMotion(this.motionLoop, () => this.disposed, group, index, options);
	}

	resize(): void {
		this.viewportHost.resize();
	}

	dispose(): void {
		if (this.disposed) {
			return;
		}
		this.disposed = true;
		this.loadSeq += 1;
		this.motionLoop.stop();
		this.smoother.reset();
		this.manualMouthOpen = null;

		if (this.gazeSource === "dom") {
			if (typeof window !== "undefined") {
				window.removeEventListener("pointermove", this.handlePointerMove);
				window.removeEventListener("blur", this.handlePointerReset);
			}
			if (typeof document !== "undefined") {
				document.removeEventListener("mouseleave", this.handlePointerReset);
			}
		}
		this.detachCurrentModel();
		this.viewportHost.dispose();
	}

	private computeContainerModelBounds(fn: typeof computeModelVisualRect): Live2DClientRect | null {
		const model = this.session.getModel();
		if (this.disposed || !this.viewportHost.getApp() || !model) {
			return null;
		}
		const rect = measureUntransformedClientRect(this.container);
		if (!rect) {
			return null;
		}
		const modelWidth = model.internalModel.width || model.internalModel.originalWidth;
		const modelHeight = model.internalModel.height || model.internalModel.originalHeight;
		return fn({
			stageWidth: rect.width,
			stageHeight: rect.height,
			modelWidth,
			modelHeight,
			display: this.display,
			fillRatio: this.fillRatio,
			offsetLeft: rect.left,
			offsetTop: rect.top,
			referenceStageWidth: this.referenceStageSize?.width,
			referenceStageHeight: this.referenceStageSize?.height,
			visibleFraction: this.session.getVisibleFraction(),
		});
	}

	private detachCurrentModel(): void {
		this.session.detach(this.viewportHost.getApp()?.stage ?? null, this.motionLoop);
		this.clearFrameTransform();
		if (!this.disposed) {
			this.onLayoutChange?.(null);
		}
	}

	private clearFrameTransform(): void {
		if (!this.lastEmittedHeadTransform) {
			return;
		}
		this.lastEmittedHeadTransform = null;
		this.onFrameTransform?.(null);
	}

	private emitFrameTransformIfNeeded(): void {
		const cb = this.onFrameTransform;
		if (!cb || this.disposed || this.viewportHost.isContextLost() || !this.session.getModel()) {
			return;
		}
		const next: Live2DHeadTransform = {
			...this.layoutBox,
			...this.session.getSampledPose(),
		};
		if (!hasHeadTransformChanged(this.lastEmittedHeadTransform, next)) {
			return;
		}
		this.lastEmittedHeadTransform = next;
		cb(next);
	}

	private applyLayout(): void {
		const app = this.viewportHost.getApp();
		const model = this.session.getModel();
		if (!app || !model) {
			return;
		}
		const stageWidth = app.renderer.screen.width;
		const stageHeight = app.renderer.screen.height;
		const modelWidth = model.internalModel.width || model.internalModel.originalWidth;
		const modelHeight = model.internalModel.height || model.internalModel.originalHeight;
		const layout = computeLive2DLayout({
			stageWidth,
			stageHeight,
			modelWidth,
			modelHeight,
			display: this.display,
			fillRatio: this.fillRatio,
			referenceStageWidth: this.referenceStageSize?.width,
			referenceStageHeight: this.referenceStageSize?.height,
		});
		model.scale.set(layout.scale);
		model.position.set(layout.x, layout.y);
		this.layoutBox = {
			centerX: layout.x,
			centerY: layout.y,
			headWidth: modelWidth * layout.scale,
			headHeight: modelHeight * layout.scale,
		};
		this.emitFrameTransformIfNeeded();
		this.onLayoutChange?.(this.getModelVisualBounds());
	}

	private readonly handlePointerMove = (ev: PointerEvent): void => {
		const canvas = this.viewportHost.getCanvas();
		if (this.disposed || !this.pointerTracking || !this.session.getModel() || !canvas) {
			return;
		}
		const rect = measureUntransformedClientRect(this.container) ?? canvas.getBoundingClientRect();
		if (rect.width <= 0 || rect.height <= 0) {
			return;
		}
		this.session.focusLocalPoint(ev.clientX - rect.left, ev.clientY - rect.top);
	};

	private readonly handlePointerReset = (): void => {
		if (!this.disposed) {
			this.session.resetFocus();
		}
	};

	private emitStatus(next: Live2DStageStatus): void {
		this.status = next;
		this.onStatusChange?.({ ...next });
	}
}

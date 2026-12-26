import type { Application } from "pixi.js";

export interface PixiStageHostCallbacks {
	onResizeLayout: () => void;
	onTickerUpdate: (deltaMs: number) => void;
	onPostRenderTick: () => void;
	onContextLost: () => void;
	onContextRestored: () => void;
}

/**
 * Encapsulates PixiJS WebGL Application creation, canvas DOM lifecycle,
 * ResizeObserver + cross-monitor DPR media-query listeners, and WebGL context recovery.
 */
export class PixiStageViewportHost {
	private readonly container: HTMLElement;
	private readonly callbacks: PixiStageHostCallbacks;
	private app: Application | null = null;
	private canvasEl: HTMLCanvasElement | null = null;
	private resizeObserver: ResizeObserver | null = null;
	private dprMediaQuery: MediaQueryList | null = null;
	private contextLost = false;
	private disposed = false;

	constructor(container: HTMLElement, callbacks: PixiStageHostCallbacks) {
		this.container = container;
		this.callbacks = callbacks;
	}

	getApp(): Application | null {
		return this.app;
	}

	getCanvas(): HTMLCanvasElement | null {
		return this.canvasEl;
	}

	getDeltaMs(): number {
		return this.app?.ticker.deltaMS ?? 16.67;
	}

	isContextLost(): boolean {
		return this.contextLost;
	}

	ensureApplication(pixiMod: typeof import("pixi.js")): Application | null {
		if (this.disposed) {
			return null;
		}
		if (this.app) {
			this.resize();
			return this.app;
		}
		const width = Math.max(1, Math.floor(this.container.clientWidth) || 320);
		const height = Math.max(1, Math.floor(this.container.clientHeight) || 320);
		const dpr = typeof window !== "undefined" ? Math.min(window.devicePixelRatio || 1, 2) : 1;

		const app = new pixiMod.Application({
			width,
			height,
			backgroundAlpha: 0,
			antialias: true,
			autoDensity: true,
			resolution: dpr,
			powerPreference: "high-performance",
		});

		const canvas = app.view as HTMLCanvasElement;
		canvas.style.width = "100%";
		canvas.style.height = "100%";
		canvas.style.display = "block";
		canvas.style.pointerEvents = "none";
		canvas.addEventListener("webglcontextlost", this.handleContextLost);
		canvas.addEventListener("webglcontextrestored", this.handleContextRestored);

		this.container.replaceChildren(canvas);
		app.ticker.add(this.handleTickerUpdate);
		// Emit DOM headwear transforms at UTILITY (-50) priority strictly AFTER Pixi's app.render()
		// (LOW = -25) invokes Live2DModel._render() -> beforeModelUpdate sampling, achieving 0-frame lag.
		app.ticker.add(this.handlePostRenderTick, undefined, pixiMod.UPDATE_PRIORITY.UTILITY);
		this.app = app;
		this.canvasEl = canvas;

		if (typeof ResizeObserver !== "undefined") {
			const observer = new ResizeObserver(() => {
				this.resize();
			});
			observer.observe(this.container);
			this.resizeObserver = observer;
		}
		this.observeDevicePixelRatio();
		return app;
	}

	resize(): void {
		if (this.disposed || !this.app) {
			return;
		}
		const width = Math.floor(this.container.clientWidth);
		const height = Math.floor(this.container.clientHeight);
		if (width <= 0 || height <= 0) {
			return;
		}
		const nextDpr = typeof window !== "undefined" ? Math.min(window.devicePixelRatio || 1, 2) : 1;
		if (Math.abs(this.app.renderer.resolution - nextDpr) > 0.001) {
			this.app.renderer.resolution = nextDpr;
		}
		this.app.renderer.resize(width, height);
		if (this.canvasEl) {
			this.canvasEl.style.width = "100%";
			this.canvasEl.style.height = "100%";
		}
		this.callbacks.onResizeLayout();
	}

	dispose(): void {
		if (this.disposed) {
			return;
		}
		this.disposed = true;
		if (this.resizeObserver) {
			this.resizeObserver.disconnect();
			this.resizeObserver = null;
		}
		this.clearDprObserver();
		if (this.canvasEl) {
			this.canvasEl.removeEventListener("webglcontextlost", this.handleContextLost);
			this.canvasEl.removeEventListener("webglcontextrestored", this.handleContextRestored);
			this.canvasEl = null;
		}
		if (this.app) {
			try {
				this.app.ticker.remove(this.handleTickerUpdate);
				this.app.ticker.remove(this.handlePostRenderTick);
			} catch {
				// Ignore ticker detach errors when app was already stopped.
			}
			try {
				this.app.destroy(true, { children: true, texture: false, baseTexture: false });
			} catch {
				// Ignore Pixi teardown errors when WebGL context is already lost.
			}
			this.app = null;
		}
	}

	private clearDprObserver(): void {
		if (!this.dprMediaQuery) {
			return;
		}
		try {
			this.dprMediaQuery.removeEventListener("change", this.handleDprChange);
		} catch {
			// Ignore listener detach errors on legacy MediaQueryList implementations.
		}
		this.dprMediaQuery = null;
	}

	private observeDevicePixelRatio(): void {
		this.clearDprObserver();
		if (this.disposed || typeof window === "undefined" || typeof window.matchMedia !== "function") {
			return;
		}
		const dpr = window.devicePixelRatio || 1;
		const mq = window.matchMedia(`(resolution: ${dpr}dppx)`);
		try {
			mq.addEventListener("change", this.handleDprChange, { once: true });
			this.dprMediaQuery = mq;
		} catch {
			// Ignore environments where MediaQueryList.addEventListener is unavailable.
		}
	}

	private readonly handleDprChange = (): void => {
		if (this.disposed) {
			return;
		}
		this.observeDevicePixelRatio();
		this.resize();
	};

	private readonly handleTickerUpdate = (): void => {
		if (this.disposed || this.contextLost || !this.app) {
			return;
		}
		this.callbacks.onTickerUpdate(this.app.ticker.deltaMS);
	};

	private readonly handlePostRenderTick = (): void => {
		if (this.disposed || this.contextLost || !this.app) {
			return;
		}
		this.callbacks.onPostRenderTick();
	};

	private readonly handleContextLost = (ev: Event): void => {
		ev.preventDefault();
		if (this.disposed) {
			return;
		}
		this.contextLost = true;
		this.callbacks.onContextLost();
	};

	private readonly handleContextRestored = (): void => {
		if (this.disposed) {
			return;
		}
		this.contextLost = false;
		this.resize();
		this.callbacks.onContextRestored();
	};
}

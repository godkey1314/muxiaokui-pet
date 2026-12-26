import type { Live2DStageEngine } from "@muxiaokui/shared";
import type { StoreApi } from "zustand";
import type { PlayerStore } from "../store/usePlayerStore.ts";

export interface StageCueControllerDeps {
	store: StoreApi<PlayerStore>;
	getLive2DEngine: () => Pick<Live2DStageEngine, "playExpression"> | null;
}

export class StageCueController {
	private readonly deps: StageCueControllerDeps;
	private ruleExpressionApplied = false;

	constructor(deps: StageCueControllerDeps) {
		this.deps = deps;
	}

	resetOnStageNotReady(): void {
		this.ruleExpressionApplied = false;
	}

	applyManualExpression(name: string): void {
		void this.deps.getLive2DEngine()?.playExpression(name);
	}

	applyRuleStepExpression(expression: string | null): void {
		if (expression) {
			this.ruleExpressionApplied = true;
			void this.deps.getLive2DEngine()?.playExpression(expression);
		} else if (this.ruleExpressionApplied) {
			this.ruleExpressionApplied = false;
			void this.deps.getLive2DEngine()?.playExpression(null);
		}
	}

	clearRuleExpressionIfOwned(): void {
		const hadRuleExpr = this.ruleExpressionApplied;
		this.ruleExpressionApplied = false;
		if (this.deps.store.getState().live2dStatus.phase !== "ready") {
			return;
		}
		if (hadRuleExpr) {
			void this.deps.getLive2DEngine()?.playExpression(null);
		}
	}
}

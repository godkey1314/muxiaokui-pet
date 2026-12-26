import { useEffect, useRef, useState } from "react";

export interface NumericDraftInputProps {
	id?: string;
	value: number;
	min: number;
	max: number;
	allowZero?: boolean;
	integer?: boolean;
	decimals?: number;
	syncKey?: string;
	placeholder?: string;
	ariaLabel?: string;
	className?: string;
	onCommit: (next: number) => void;
}

function formatNumericValue(value: number, integer: boolean, decimals: number): string {
	if (!Number.isFinite(value)) {
		return "0";
	}
	if (integer) {
		return String(Math.round(value));
	}
	return String(Number(value.toFixed(decimals)));
}

function normalizeCommittedNumber(
	raw: string,
	fallback: number,
	min: number,
	max: number,
	allowZero: boolean,
	integer: boolean,
	decimals: number,
): number {
	const trimmed = raw.trim();
	if (trimmed === "") {
		if (allowZero) {
			return 0;
		}
		const base = Number.isFinite(fallback) ? fallback : min;
		const clamped = Math.max(min, Math.min(max, base));
		return integer ? Math.round(clamped) : Number(clamped.toFixed(decimals));
	}
	const parsed = Number(trimmed);
	if (!Number.isFinite(parsed)) {
		const base = Number.isFinite(fallback) ? fallback : allowZero ? 0 : min;
		if (allowZero && base === 0) {
			return 0;
		}
		const clamped = Math.max(min, Math.min(max, base));
		return integer ? Math.round(clamped) : Number(clamped.toFixed(decimals));
	}
	if (allowZero && min > 0 && parsed <= 0) {
		return 0;
	}
	const clamped = Math.max(min, Math.min(max, parsed));
	return integer ? Math.round(clamped) : Number(clamped.toFixed(decimals));
}

/**
 * Controlled numeric input with a free-form string draft so clearing or typing multi-digit
 * numbers (e.g. `3000` when `min=200`) never clamps mid-keystroke. Values are committed
 * gently when valid and clamped cleanly on blur or Enter.
 */
export function NumericDraftInput({
	id,
	value,
	min,
	max,
	allowZero = false,
	integer = true,
	decimals = 2,
	syncKey,
	placeholder,
	ariaLabel,
	className = "h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 font-mono text-xs focus:border-amber-500 focus:outline-none",
	onCommit,
}: NumericDraftInputProps) {
	const [draft, setDraft] = useState(() => formatNumericValue(value, integer, decimals));
	const focusedRef = useRef(false);
	const dirtySinceFocusRef = useRef(false);
	const prevSyncKeyRef = useRef(syncKey);

	useEffect(() => {
		const keyChanged = prevSyncKeyRef.current !== syncKey;
		prevSyncKeyRef.current = syncKey;
		if (keyChanged || !focusedRef.current) {
			dirtySinceFocusRef.current = false;
			setDraft(formatNumericValue(value, integer, decimals));
		}
	}, [value, integer, decimals, syncKey]);

	function handleChange(raw: string) {
		dirtySinceFocusRef.current = true;
		setDraft(raw);
		const trimmed = raw.trim();
		if (trimmed === "") {
			if (allowZero && value !== 0) {
				onCommit(0);
			}
			return;
		}
		if (trimmed === "-" || trimmed.endsWith(".")) {
			return;
		}
		const parsed = Number(trimmed);
		if (!Number.isFinite(parsed)) {
			return;
		}
		if (allowZero && parsed === 0) {
			onCommit(0);
			return;
		}
		if (parsed > max) {
			const clampedMax = integer ? Math.round(max) : Number(max.toFixed(decimals));
			if (clampedMax !== value) {
				onCommit(clampedMax);
			}
			return;
		}
		if (parsed >= min && parsed <= max) {
			const normalized = integer ? Math.round(parsed) : Number(parsed.toFixed(decimals));
			if (!integer || Math.abs(parsed - normalized) < 1e-9) {
				onCommit(normalized);
			}
		}
	}

	function commitDraft() {
		if (!dirtySinceFocusRef.current) {
			return;
		}
		dirtySinceFocusRef.current = false;
		const next = normalizeCommittedNumber(draft, value, min, max, allowZero, integer, decimals);
		setDraft(formatNumericValue(next, integer, decimals));
		if (next !== value) {
			onCommit(next);
		}
	}

	return (
		<input
			id={id}
			type="text"
			inputMode={integer ? "numeric" : "decimal"}
			value={draft}
			placeholder={placeholder}
			aria-label={ariaLabel}
			onFocus={() => {
				focusedRef.current = true;
				dirtySinceFocusRef.current = false;
			}}
			onChange={(e) => handleChange(e.target.value)}
			onBlur={() => {
				focusedRef.current = false;
				commitDraft();
			}}
			onKeyDown={(e) => {
				if (e.key === "Enter") {
					e.preventDefault();
					focusedRef.current = false;
					commitDraft();
					e.currentTarget.blur();
				}
			}}
			className={className}
		/>
	);
}

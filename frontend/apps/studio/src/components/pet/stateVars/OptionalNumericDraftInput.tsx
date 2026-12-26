import { useEffect, useRef, useState } from "react";
import { formatOptionalNumericValue } from "./stateVarHelpers";

export interface OptionalNumericDraftInputProps {
	value: number | undefined;
	min: number;
	max: number;
	decimals?: number;
	syncKey?: string;
	placeholder?: string;
	ariaLabel?: string;
	onCommit: (next: number | undefined) => void;
}

export function OptionalNumericDraftInput({
	value,
	min,
	max,
	decimals = 2,
	syncKey,
	placeholder = "不限制",
	ariaLabel,
	onCommit,
}: OptionalNumericDraftInputProps) {
	const [draft, setDraft] = useState(() => formatOptionalNumericValue(value, decimals));
	const focusedRef = useRef(false);
	const dirtySinceFocusRef = useRef(false);
	const prevSyncKeyRef = useRef(syncKey);

	useEffect(() => {
		const keyChanged = prevSyncKeyRef.current !== syncKey;
		prevSyncKeyRef.current = syncKey;
		if (keyChanged || !focusedRef.current) {
			dirtySinceFocusRef.current = false;
			setDraft(formatOptionalNumericValue(value, decimals));
		}
	}, [value, decimals, syncKey]);

	function handleChange(raw: string) {
		dirtySinceFocusRef.current = true;
		setDraft(raw);
		const trimmed = raw.trim();
		if (trimmed === "") {
			if (value !== undefined) {
				onCommit(undefined);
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
		if (parsed >= min && parsed <= max) {
			const normalized = Number(parsed.toFixed(decimals));
			if (normalized !== value) {
				onCommit(normalized);
			}
		}
	}

	function commitDraft() {
		if (!dirtySinceFocusRef.current) {
			return;
		}
		dirtySinceFocusRef.current = false;
		const trimmed = draft.trim();
		if (trimmed === "") {
			setDraft("");
			if (value !== undefined) {
				onCommit(undefined);
			}
			return;
		}
		const parsed = Number(trimmed);
		if (!Number.isFinite(parsed)) {
			setDraft(formatOptionalNumericValue(value, decimals));
			return;
		}
		const clamped = Math.max(min, Math.min(max, parsed));
		const normalized = Number(clamped.toFixed(decimals));
		setDraft(formatOptionalNumericValue(normalized, decimals));
		if (normalized !== value) {
			onCommit(normalized);
		}
	}

	return (
		<input
			type="text"
			inputMode="decimal"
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
			className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 font-mono text-xs focus:border-amber-500 focus:outline-none"
		/>
	);
}

import {
	type Live2DHeadTransform,
	type PetAnimationPlacement,
	computePropOverlayTransform,
} from "@muxiaokui/shared";
import type { CSSProperties } from "react";
import { type BuiltinPropKind, hasValidHeadBox, toMotionCss } from "./stageOverlayUtils.ts";

const BUILTIN_PROP_PLACEMENTS: Record<
	BuiltinPropKind,
	{ placement: Partial<PetAnimationPlacement>; fallbackLeft: string; fallbackTop: string }
> = {
	angry_vein: {
		placement: { offsetX: 0.2, offsetY: -0.26, scale: 0.2, rotation: 6 },
		fallbackLeft: "63%",
		fallbackTop: "27%",
	},
	dizzy_stars: {
		placement: { offsetX: 0, offsetY: -0.44, scale: 0.44, rotation: 0 },
		fallbackLeft: "50%",
		fallbackTop: "21%",
	},
	butterfly: {
		placement: { offsetX: 0.28, offsetY: -0.18, scale: 0.24, rotation: -8 },
		fallbackLeft: "28%",
		fallbackTop: "32%",
	},
	drool: {
		placement: { offsetX: 0.08, offsetY: 0.04, scale: 0.14, rotation: 0 },
		fallbackLeft: "54%",
		fallbackTop: "48%",
	},
	hula_hoop: {
		placement: { offsetX: 0, offsetY: 0.22, scale: 0.56, rotation: 0 },
		fallbackLeft: "50%",
		fallbackTop: "67%",
	},
	kite: {
		placement: { offsetX: 0.3, offsetY: -0.36, scale: 0.36, rotation: 10 },
		fallbackLeft: "76%",
		fallbackTop: "24%",
	},
	heart: {
		placement: { offsetX: 0.26, offsetY: -0.28, scale: 0.22, rotation: 0 },
		fallbackLeft: "67%",
		fallbackTop: "30%",
	},
	sparkle: {
		placement: { offsetX: 0.28, offsetY: -0.28, scale: 0.22, rotation: 0 },
		fallbackLeft: "70%",
		fallbackTop: "30%",
	},
};

export function BuiltinPropOverlay({
	kind,
	layoutHead,
}: {
	kind: BuiltinPropKind;
	layoutHead: Live2DHeadTransform | null;
}) {
	const spec = BUILTIN_PROP_PLACEMENTS[kind];
	const anchorStyle: CSSProperties = hasValidHeadBox(layoutHead)
		? (() => {
				const tf = computePropOverlayTransform(spec.placement, layoutHead);
				const sizePx = Math.max(16, Math.round(tf.size));
				return {
					left: 0,
					top: 0,
					width: `${sizePx}px`,
					height: `${sizePx}px`,
					transform: tf.cssTransform,
					display: "flex",
					alignItems: "center",
					justifyContent: "center",
				};
			})()
		: { left: spec.fallbackLeft, top: spec.fallbackTop, transform: "translate(-50%, -50%)" };

	const svgClass = hasValidHeadBox(layoutHead)
		? "h-full w-full overflow-visible"
		: "overflow-visible";

	switch (kind) {
		case "angry_vein":
			return (
				<div
					data-testid="pet-prop-angry-vein"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="pet-angry-pulse h-full w-full">
						<svg width="46" height="46" viewBox="0 0 48 48" aria-hidden="true" className={svgClass}>
							<g
								fill="none"
								stroke="#5a3e2b"
								strokeWidth="7.5"
								strokeLinecap="round"
								strokeLinejoin="round"
							>
								<path d="M 18 8 Q 20 18 10 20" />
								<path d="M 30 8 Q 28 18 38 20" />
								<path d="M 18 40 Q 20 30 10 28" />
								<path d="M 30 40 Q 28 30 38 28" />
							</g>
							<g
								fill="none"
								stroke="#e04336"
								strokeWidth="4.2"
								strokeLinecap="round"
								strokeLinejoin="round"
							>
								<path d="M 18 8 Q 20 18 10 20" />
								<path d="M 30 8 Q 28 18 38 20" />
								<path d="M 18 40 Q 20 30 10 28" />
								<path d="M 30 40 Q 28 30 38 28" />
							</g>
						</svg>
					</div>
				</div>
			);

		case "dizzy_stars":
			return (
				<div
					data-testid="pet-prop-dizzy-stars"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="pet-dizzy-orbit relative flex h-full w-full items-center justify-center">
						<svg
							width="144"
							height="54"
							viewBox="0 0 144 54"
							aria-hidden="true"
							className={svgClass}
						>
							<ellipse
								cx="72"
								cy="28"
								rx="58"
								ry="15"
								fill="none"
								stroke="#e9a93b"
								strokeWidth="2.2"
								strokeDasharray="6 6"
								opacity="0.75"
							/>
							<g className="pet-prop-pop">
								<polygon
									points="18,16 21,23 28,24 22.5,29 24,36 18,32.5 12,36 13.5,29 8,24 15,23"
									fill="#ffd966"
									stroke="#5a3e2b"
									strokeWidth="2"
									strokeLinejoin="round"
								/>
							</g>
							<g>
								<polygon
									points="72,4 74.5,10 81,11 76,15 77.5,21 72,18 66.5,21 68,15 63,11 69.5,10"
									fill="#ff9e6d"
									stroke="#5a3e2b"
									strokeWidth="2"
									strokeLinejoin="round"
								/>
							</g>
							<g>
								<polygon
									points="126,18 128.5,24 135,25 130,29 131.5,35 126,32 120.5,35 122,29 117,25 123.5,24"
									fill="#ffe68a"
									stroke="#5a3e2b"
									strokeWidth="2"
									strokeLinejoin="round"
								/>
							</g>
						</svg>
					</div>
				</div>
			);

		case "butterfly":
			return (
				<div
					data-testid="pet-prop-butterfly"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="h-full w-full" style={toMotionCss("float")}>
						<svg width="46" height="40" viewBox="0 0 46 40" aria-hidden="true" className={svgClass}>
							<ellipse
								cx="14"
								cy="15"
								rx="9"
								ry="7"
								transform="rotate(-20 14 15)"
								fill="#ffd978"
								stroke="#5a3e2b"
								strokeWidth="2"
							/>
							<ellipse
								cx="32"
								cy="15"
								rx="9"
								ry="7"
								transform="rotate(20 32 15)"
								fill="#ffd978"
								stroke="#5a3e2b"
								strokeWidth="2"
							/>
							<ellipse
								cx="16"
								cy="26"
								rx="6"
								ry="5"
								fill="#f7a48c"
								stroke="#5a3e2b"
								strokeWidth="1.9"
							/>
							<ellipse
								cx="30"
								cy="26"
								rx="6"
								ry="5"
								fill="#f7a48c"
								stroke="#5a3e2b"
								strokeWidth="1.9"
							/>
							<rect x="21.5" y="13" width="3" height="16" rx="1.5" fill="#5a3e2b" />
							<path
								d="M 22 13 Q 18 7 15 8 M 24 13 Q 28 7 31 8"
								fill="none"
								stroke="#5a3e2b"
								strokeWidth="1.7"
								strokeLinecap="round"
							/>
						</svg>
					</div>
				</div>
			);

		case "drool":
			return (
				<div
					data-testid="pet-prop-drool"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="h-full w-full" style={toMotionCss("float")}>
						<svg width="24" height="36" viewBox="0 0 24 36" aria-hidden="true" className={svgClass}>
							<path
								d="M 12 3 C 15 11 19 18 19 24 C 19 28.5 15.8 32 12 32 C 8.2 32 5 28.5 5 24 C 5 18 9 11 12 3 Z"
								fill="#bfe9ff"
								stroke="#5a3e2b"
								strokeWidth="2"
							/>
							<circle cx="9.5" cy="23" r="2" fill="#ffffff" opacity="0.85" />
						</svg>
					</div>
				</div>
			);

		case "hula_hoop":
			return (
				<div
					data-testid="pet-prop-hula-hoop"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="h-full w-full" style={toMotionCss("shake")}>
						<svg
							width="176"
							height="58"
							viewBox="0 0 176 58"
							aria-hidden="true"
							className={svgClass}
						>
							<ellipse
								cx="88"
								cy="29"
								rx="78"
								ry="18"
								fill="none"
								stroke="#5a3e2b"
								strokeWidth="10"
							/>
							<ellipse
								cx="88"
								cy="29"
								rx="78"
								ry="18"
								fill="none"
								stroke="#f3be54"
								strokeWidth="5.5"
							/>
							<ellipse
								cx="88"
								cy="29"
								rx="78"
								ry="18"
								fill="none"
								stroke="#d94b3e"
								strokeWidth="5.5"
								strokeDasharray="18 22"
							/>
						</svg>
					</div>
				</div>
			);

		case "kite":
			return (
				<div
					data-testid="pet-prop-kite"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="h-full w-full" style={toMotionCss("float")}>
						<svg width="64" height="76" viewBox="0 0 64 76" aria-hidden="true" className={svgClass}>
							<path
								d="M 32 6 L 54 26 L 32 48 L 10 26 Z"
								fill="#ffdf8e"
								stroke="#5a3e2b"
								strokeWidth="2.3"
								strokeLinejoin="round"
							/>
							<path d="M 32 6 L 54 26 L 32 26 Z" fill="#d94b3e" opacity="0.85" />
							<path d="M 32 6 L 32 48 M 10 26 L 54 26" stroke="#5a3e2b" strokeWidth="1.6" />
							<path
								d="M 32 48 Q 22 57 34 64 Q 44 69 36 74"
								fill="none"
								stroke="#5a3e2b"
								strokeWidth="2"
								strokeLinecap="round"
							/>
							<circle cx="28" cy="56" r="2.8" fill="#d94b3e" stroke="#5a3e2b" strokeWidth="1.4" />
							<circle cx="37" cy="64" r="2.8" fill="#3e9e7a" stroke="#5a3e2b" strokeWidth="1.4" />
						</svg>
					</div>
				</div>
			);

		case "heart":
			return (
				<div
					data-testid="pet-prop-heart"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="h-full w-full" style={toMotionCss("float")}>
						<svg width="44" height="40" viewBox="0 0 44 40" aria-hidden="true" className={svgClass}>
							<path
								d="M 22 33 C 12 25 6 19 6 13 C 6 8.5 9.5 5.5 13.8 5.5 C 17 5.5 19.8 7.5 22 10.5 C 24.2 7.5 27 5.5 30.2 5.5 C 34.5 5.5 38 8.5 38 13 C 38 19 32 25 22 33 Z"
								fill="#f06b63"
								stroke="#5a3e2b"
								strokeWidth="2.2"
								strokeLinejoin="round"
							/>
							<circle cx="14" cy="12" r="2.1" fill="#fff6eb" />
						</svg>
					</div>
				</div>
			);

		case "sparkle":
			return (
				<div
					data-testid="pet-prop-sparkle"
					className="pointer-events-none absolute"
					style={anchorStyle}
				>
					<div className="h-full w-full" style={toMotionCss("pop")}>
						<svg width="46" height="46" viewBox="0 0 46 46" aria-hidden="true" className={svgClass}>
							<path
								d="M 23 5 L 27 18 L 40 22 L 27 26 L 23 39 L 19 26 L 6 22 L 19 18 Z"
								fill="#ffe082"
								stroke="#5a3e2b"
								strokeWidth="2.1"
								strokeLinejoin="round"
							/>
							<circle cx="36" cy="11" r="3" fill="#f06b63" stroke="#5a3e2b" strokeWidth="1.6" />
						</svg>
					</div>
				</div>
			);
	}
}

import type { MinigameView } from "@muxiaokui/shared";
import type { RefObject } from "react";
import { useState } from "react";

export interface PetMinigameTrayProps {
	open: boolean;
	compact?: boolean;
	trayRef: RefObject<HTMLDivElement | null>;
	games: readonly MinigameView[];
	loading: boolean;
	activeGameId: string | null;
	onSelectGame: (gameId: string) => void;
	onClose: () => void;
}

export function PetMinigameTray({
	open,
	compact = false,
	trayRef,
	games,
	loading,
	activeGameId,
	onSelectGame,
	onClose,
}: PetMinigameTrayProps) {
	const [brokenUrls, setBrokenUrls] = useState<Record<string, boolean>>({});

	if (!open) {
		return null;
	}

	return (
		<div
			ref={trayRef}
			data-testid="pet-minigame-tray"
			className={`pet-feeding-tray pet-bubble-pop pointer-events-auto relative w-full max-w-full text-[#3e291c] select-none ${
				compact ? "rounded-[18px] px-2 py-1.5" : "rounded-[22px] px-3 py-2"
			}`}
		>
			{/* Header + Close */}
			<div className={`flex items-center justify-between gap-1.5 ${compact ? "mb-1" : "mb-1.5"}`}>
				<div className="flex min-w-0 items-center gap-1.5">
					<span aria-hidden="true" className={compact ? "text-[12px]" : "text-[13px]"}>
						🎮
					</span>
					<span
						className={`truncate font-extrabold text-[#3e291c] ${
							compact ? "text-[10.5px]" : "text-[11.5px]"
						}`}
					>
						桌宠小游戏
					</span>
					<span
						className={`shrink-0 rounded-full border border-[#5a3e2b]/22 bg-[#fff6e2] font-bold text-[#7a4b0b] ${
							compact ? "px-1.5 py-0 text-[9px]" : "px-2 py-0.5 text-[10px]"
						}`}
					>
						{games.length} 款
					</span>
				</div>
				<button
					type="button"
					aria-label="收起小游戏托盘"
					onClick={onClose}
					className={`flex shrink-0 items-center justify-center rounded-full border border-[#5a3e2b]/30 bg-[#fff5e1] font-bold text-[#7b5d47] transition hover:bg-[#ffe8be] hover:text-[#3e291c] ${
						compact ? "h-4 w-4 text-[10px]" : "h-5 w-5 text-[12px]"
					}`}
				>
					×
				</button>
			</div>

			{/* Hint line */}
			<div
				className={`truncate font-bold text-[#7b5d47] ${
					compact ? "mb-1 text-[9.5px]" : "mb-1.5 text-[10.5px]"
				}`}
			>
				{compact ? "点选图标立即开玩" : "点选小游戏图标，自动展开专属画框一起玩"}
			</div>

			{/* Scrollable Game Icon + Name Grid */}
			{loading && games.length === 0 ? (
				<div className="rounded-xl border border-dashed border-[#5a3e2b]/25 bg-[#fffdf8]/70 px-3 py-3 text-center text-[10.5px] font-medium text-[#7b5d47]">
					正在加载小游戏…
				</div>
			) : games.length === 0 ? (
				<div className="rounded-xl border border-dashed border-[#5a3e2b]/25 bg-[#fffdf8]/70 px-3 py-3 text-center text-[10.5px] leading-relaxed font-medium text-[#7b5d47]">
					<div>暂时还没有启用的小游戏哦～</div>
					<div className="mt-0.5 text-[9.5px] opacity-80">
						请先添加或启用至少一款本地小游戏后再来玩吧
					</div>
				</div>
			) : (
				<div
					className={`pet-cream-scroll grid max-h-[156px] overflow-y-auto pr-0.5 ${
						compact ? "grid-cols-4 gap-1" : "grid-cols-5 gap-1.5"
					}`}
				>
					{games.map((game) => {
						const coverUrl = game.coverUrl && !brokenUrls[game.coverUrl] ? game.coverUrl : null;
						const isLandscape = game.frame.orientation === "landscape";
						const isSelected = activeGameId === game.id;
						const titleText = `${game.name} · ${isLandscape ? "横屏" : "竖屏"} ${game.frame.baseWidth}×${game.frame.baseHeight} · 最高分 ${game.record.bestScore} · 玩过 ${game.record.playCount} 次`;

						return (
							<button
								key={game.id}
								type="button"
								data-testid={`pet-minigame-tile-${game.id}`}
								title={titleText}
								onClick={() => onSelectGame(game.id)}
								className={`pet-snack-chip group relative flex min-w-0 cursor-pointer flex-col items-center transition hover:-translate-y-0.5 ${
									compact
										? "gap-0.5 rounded-xl border-[1.4px] px-0.5 py-1"
										: "gap-0.5 rounded-2xl border-[1.8px] px-1 py-1.5"
								} ${
									isSelected
										? "border-[#c98722] bg-[#fff0c4] ring-1 ring-[#e9a93b]"
										: "border-[#5a3e2b]/40 bg-[#fffdf8] hover:border-[#d94b3e] hover:bg-[#fff6e0]"
								}`}
							>
								<span
									aria-hidden="true"
									className={`absolute top-0.5 right-0.5 rounded-full bg-[#f8e7be] font-extrabold text-[#7a4b0b] ${
										compact ? "px-1 text-[7.5px] leading-[12px]" : "px-1 text-[8px] leading-[13px]"
									}`}
								>
									{isLandscape ? "横" : "竖"}
								</span>
								<span
									className={`flex items-center justify-center overflow-hidden rounded-lg ${
										compact ? "h-7 w-7" : "h-9 w-9"
									}`}
								>
									{coverUrl ? (
										<img
											src={coverUrl}
											alt={game.name}
											draggable={false}
											onError={() =>
												setBrokenUrls((prev) => ({
													...prev,
													[coverUrl]: true,
												}))
											}
											className="h-full w-full select-none object-contain"
										/>
									) : (
										<span aria-hidden="true" className={compact ? "text-base" : "text-xl"}>
											🎮
										</span>
									)}
								</span>
								<span
									className={`max-w-full truncate font-bold text-[#5a3e2b] ${
										compact ? "text-[9px] leading-tight" : "text-[10px]"
									}`}
								>
									{game.name}
								</span>
							</button>
						);
					})}
				</div>
			)}
		</div>
	);
}

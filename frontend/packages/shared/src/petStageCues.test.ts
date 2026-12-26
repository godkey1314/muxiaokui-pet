import { findTrailingPartialStageCueStart, stripInlineStageCues } from "./petStageCues.ts";

function assert(condition: unknown, message: string): asserts condition {
	if (!condition) {
		throw new Error(`Assertion failed: ${message}`);
	}
}

function assertEqual<T>(actual: T, expected: T, message: string): void {
	if (actual !== expected) {
		throw new Error(
			`Assertion failed (${message}): expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
		);
	}
}

function testAllWhitelistedTokensStrip(): void {
	// Parity copy of backend/internal/engine/voice.go whitelistedStageCueList.
	const whitelistedTokens = [
		"开心",
		"高兴",
		"笑",
		"happy",
		"害羞",
		"脸红",
		"害臊",
		"shy",
		"生气",
		"气呼呼",
		"哼",
		"angry",
		"思考",
		"疑惑",
		"琢磨",
		"thinking",
		"惊讶",
		"吃惊",
		"哇",
		"surprised",
		"伤心",
		"难过",
		"委屈",
		"sad",
		"打盹",
		"犯困",
		"困",
		"sleepy",
		"晕",
		"头晕",
		"晕乎乎",
		"dizzy",
		"点头",
		"嗯嗯",
		"nod",
		"眨眼",
		"俏皮",
		"wink",
	];
	const bracketPairs: readonly (readonly [string, string])[] = [
		["【", "】"],
		["[", "]"],
		["[", "】"],
		["【", "]"],
	];
	for (const token of whitelistedTokens) {
		for (const [open, close] of bracketPairs) {
			const sample = `${open}${token}${close}测试一句`;
			assertEqual(stripInlineStageCues(sample), "测试一句", `strips ${open}${token}${close}`);
			assertEqual(
				stripInlineStageCues(`${open}${token.toUpperCase()}${close}测试一句`),
				"测试一句",
				`case-insensitive ASCII token stripped ${open}${token}${close}`,
			);
		}
	}
}

function testNonWhitelistedBracketsPreservedAndAsciiSpacing(): void {
	const text = "【重要通知】今天[2026]年也要开心哦！【开心】我们[1]起出发吧～";
	assertEqual(
		stripInlineStageCues(text),
		"【重要通知】今天[2026]年也要开心哦！我们[1]起出发吧～",
		"non-whitelisted brackets preserved verbatim",
	);

	// ASCII word separation and duplicate space collapsing across consecutive cues.
	assertEqual(stripInlineStageCues("foo[happy][wink]bar"), "foo bar", "ASCII word separation");
	assertEqual(
		stripInlineStageCues("hello [happy] [wink] world"),
		"hello world",
		"duplicate ASCII spaces collapsed across consecutive cues",
	);
	assertEqual(
		stripInlineStageCues("hello [happy][wink] world"),
		"hello world",
		"adjacent cues between spaces collapse cleanly",
	);

	// Nested unclosed open bracket before a valid cue must not swallow the valid cue.
	const nested = "【未闭合【眨眼】你好";
	assertEqual(stripInlineStageCues(nested), "【未闭合你好", "outer unclosed bracket preserved");
}

function testStreamingCharByCharPartialHold(): void {
	const stream = "【开心】好呀！😀【害羞】别夸我啦～[WINK]";
	let acc = "";
	for (const ch of Array.from(stream)) {
		acc += ch;
		const visible = stripInlineStageCues(acc, { trimTrailingPartial: true });
		assert(
			!visible.includes("【") && !visible.includes("["),
			`partial stage cue bracket must never leak into visible text: ${JSON.stringify(visible)} (acc=${JSON.stringify(acc)})`,
		);
	}
	assertEqual(
		stripInlineStageCues(acc, { trimTrailingPartial: true }),
		"好呀！😀别夸我啦～",
		"final stripped subtitle preserves emoji and prose cleanly",
	);
}

function testPartialStageCueBoundaryGuards(): void {
	assert(findTrailingPartialStageCueStart("你好【") === 2, "lone open bracket holds");
	assert(findTrailingPartialStageCueStart("你好【开") === 2, "valid prefix 【开 holds");
	assert(findTrailingPartialStageCueStart("你好【开心 ") === 2, "complete token + space holds");
	assertEqual(
		findTrailingPartialStageCueStart("你好【开 "),
		-1,
		"incomplete token followed by space does not hold",
	);
	assertEqual(
		findTrailingPartialStageCueStart("你好【重要"),
		-1,
		"non-whitelisted prefix releases immediately",
	);
	assertEqual(
		findTrailingPartialStageCueStart("你好【开心】"),
		-1,
		"already closed bracket does not hold",
	);
	assertEqual(
		findTrailingPartialStageCueStart(`你好【${" ".repeat(20)}`),
		-1,
		"overlong unclosed whitespace bracket stops holding",
	);

	// Exact 14 vs 15 inner-rune boundary parity (zero flash-then-strip mismatch).
	assertEqual(
		findTrailingPartialStageCueStart("[   surprised  "),
		0,
		"14 inner runes unclosed holds consistently",
	);
	assertEqual(
		stripInlineStageCues("[   surprised  ]hello"),
		"hello",
		"14 inner runes closed strips consistently",
	);
	assertEqual(
		findTrailingPartialStageCueStart("[    surprised  "),
		-1,
		"15 inner runes unclosed does not hold",
	);
	assertEqual(
		stripInlineStageCues("[    surprised  ]hello"),
		"[    surprised  ]hello",
		"15 inner runes closed is preserved consistently",
	);
}

testAllWhitelistedTokensStrip();
testNonWhitelistedBracketsPreservedAndAsciiSpacing();
testStreamingCharByCharPartialHold();
testPartialStageCueBoundaryGuards();

console.log("PASS: shared/src/petStageCues.test.ts (4 test suites passed)");

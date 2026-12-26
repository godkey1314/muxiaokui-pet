package engine

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/provider/tts"
)

func TestSentenceSplitterStreamingAndMarkdownCleaning(t *testing.T) {
	sp := NewSentenceSplitter()
	var got []string
	// Cohesive 1-2 sentence companion reply (<24 runes at first punct) stays intact until strong threshold or Flush,
	// preventing mid-reply zero-shot timbre resets.
	shortChunks := []string{
		"**今天**风很轻，",
		"我在这儿陪你聊会儿天。",
	}
	for _, c := range shortChunks {
		got = append(got, sp.Push(c)...)
	}
	if len(got) != 0 {
		t.Fatalf("expected short 16-rune reply held in one cohesive TTS segment until flush, got %#v", got)
	}
	if tail := sp.Flush(); tail != "" {
		got = append(got, tail)
	}
	if len(got) != 1 || got[0] != "今天风很轻，我在这儿陪你聊会儿天。" {
		t.Fatalf("unexpected cohesive flushed segment: %#v", got)
	}

	// Longer multi-sentence reply splits once strong punctuation reaches >=24 runes (first) and >=28 runes (next).
	sp.Reset()
	var multi []string
	for _, c := range []string{
		"**今天**风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。",
		"有什么心事都可以慢慢说给我听，反正晚上时间还长着呢，咱们边喝茶边聊也不着急！",
		"尾句无标点",
	} {
		multi = append(multi, sp.Push(c)...)
	}
	if tail := sp.Flush(); tail != "" {
		multi = append(multi, tail)
	}
	if len(multi) != 3 {
		t.Fatalf("expected 3 cohesive segments for long reply, got %d: %#v", len(multi), multi)
	}
	if multi[0] != "今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿。" {
		t.Fatalf("unexpected first long segment: %q", multi[0])
	}
	if multi[1] != "有什么心事都可以慢慢说给我听，反正晚上时间还长着呢，咱们边喝茶边聊也不着急！" {
		t.Fatalf("unexpected second long segment: %q", multi[1])
	}
	if multi[2] != "尾句无标点" {
		t.Fatalf("unexpected tail segment: %q", multi[2])
	}

	// First phrase thresholds: >=24 strong punct, >=44 weak punct, >=58 hard max without punctuation.
	sp.Reset()
	first24 := sp.Push("今天风很轻，我陪你聊聊最近发生的小事吧好吗。")
	if len(first24) != 0 {
		t.Fatalf("expected 22-rune sentence (<24) to wait before flush, got %#v", first24)
	}
	sp.Reset()
	firstStrong := sp.Push("今天风很轻，我在这儿陪你聊聊最近发生的各种新鲜事儿。")
	if len(firstStrong) != 1 {
		t.Fatalf("expected >=24 rune first sentence to split on strong punct, got %#v", firstStrong)
	}

	sp.Reset()
	if tooShortWeak := sp.Push("今天风很轻我在这儿陪你慢慢聊一聊最近发生的那些好玩又新鲜的小事情一直聊到傍晚时分，"); len(tooShortWeak) != 0 {
		t.Fatalf("expected 41-rune weak punct (<%d) to stay buffered, got %#v", firstSentenceWeakMinRunes, tooShortWeak)
	}
	sp.Reset()
	firstWeak := sp.Push("今天风很轻我在这儿陪你慢慢聊一聊最近发生的那些好玩又新鲜的小事情顺便一起散散步聊到傍晚时分，后面接着说。")
	if tail := sp.Flush(); tail != "" {
		firstWeak = append(firstWeak, tail)
	}
	if len(firstWeak) != 2 || len([]rune(firstWeak[0])) < firstSentenceWeakMinRunes || len([]rune(firstWeak[0])) >= firstSentenceHardMaxRunes {
		t.Fatalf("expected first weak-punct split in [%d,%d), got %#v", firstSentenceWeakMinRunes, firstSentenceHardMaxRunes, firstWeak)
	}

	// First phrase without any punctuation hard-flushes at 58 runes, and subsequent unpunctuated text hard-flushes at 72 runes.
	sp.Reset()
	longUnpunct := strings.Repeat("今天咱们先一起去前面看看风景然后再慢慢聊聊天", 8) + "。"
	fastNoPunct := sp.Push(longUnpunct)
	if tail := sp.Flush(); tail != "" {
		fastNoPunct = append(fastNoPunct, tail)
	}
	if len(fastNoPunct) < 3 || len([]rune(fastNoPunct[0])) != firstSentenceHardMaxRunes || len([]rune(fastNoPunct[1])) != hardSentenceMaxRunes {
		t.Fatalf("expected unpunctuated hard-flush at %d (first) and %d (next), got lens=[%d,%d] segs=%#v",
			firstSentenceHardMaxRunes, hardSentenceMaxRunes,
			len([]rune(fastNoPunct[0])), len([]rune(fastNoPunct[1])), fastNoPunct)
	}

	// Subsequent long clause splits softly on weak pause punctuation once >=48 runes (well below 72 hard max).
	sp.Reset()
	var longOut []string
	longOut = append(longOut, sp.Push("先来一句超过二十四个字的完整开场白，这样第一段就会顺滑切出。")...)
	longOut = append(longOut, sp.Push("这是一段一直没有句号但中间带有逗号停顿的续写内容用来验证四十八字以上的弱标点切分逻辑确保语音连贯，后面紧跟着收尾内容。")...)
	if tail := sp.Flush(); tail != "" {
		longOut = append(longOut, tail)
	}
	if len(longOut) != 3 || len([]rune(longOut[1])) < softClauseSplitRunes || len([]rune(longOut[1])) >= hardSentenceMaxRunes {
		t.Fatalf("expected intro + 2 soft-split segments (mid len in [%d,%d)), got %#v", softClauseSplitRunes, hardSentenceMaxRunes, longOut)
	}

	// Markdown bullets/headings are stripped without mangling negative numbers like "-5℃".
	sp.Reset()
	cleaned := cleanSpokenText("# 标题\n- 第一条\n室外温度是\n-5℃ 记得加衣")
	if !strings.Contains(cleaned, "-5℃") || strings.Contains(cleaned, "# ") || strings.HasPrefix(cleaned, "- ") {
		t.Fatalf("cleanSpokenText mangled negative number or failed to strip markdown prefix: %q", cleaned)
	}
}

func TestStageDirectionAndSilentMarkerStrippingAndHolding(t *testing.T) {
	// Full-width, half-width, nested, and mixed parenthesized stage directions are stripped from spoken text.
	got := cleanSpokenText("（轻笑一声）哎呀，(凑近屏幕(眨了眨眼))这招我早就看穿啦！（叉腰得意)")
	if got != "哎呀，这招我早就看穿啦！" {
		t.Fatalf("unexpected stage-direction stripped text: %q", got)
	}

	// Unclosed stage direction holds splitting even when strong punctuation appears inside the unclosed paren.
	sp := NewSentenceSplitter()
	part1 := sp.Push("今天风很轻，我在这儿陪你聊会儿天，顺便听你讲讲最近发生的新鲜事儿（笑着看向你。正准备")
	if len(part1) != 0 {
		t.Fatalf("expected splitter to hold while stage direction paren is unclosed, got %#v", part1)
	}
	part2 := sp.Push("挥挥手）行吧。")
	if tail := sp.Flush(); tail != "" {
		part2 = append(part2, tail)
	}
	joined := strings.Join(part2, "")
	if strings.Contains(joined, "笑着") || strings.Contains(joined, "挥挥手") || !strings.Contains(joined, "行吧。") {
		t.Fatalf("expected closed stage direction stripped cleanly, got %q", joined)
	}

	// Pathologically long unclosed parenthesis (>maxStageDirectionRunes) does not swallow the entire turn.
	longParen := "（" + strings.Repeat("一直在说话", 20)
	if hasUnclosedStageParen(longParen) {
		t.Fatalf("overlong unclosed paren should stop holding to avoid swallowing entire turn")
	}

	// Silent standby control markers ([silent] / 【SILENT】) are stripped from TTS and held during partial streaming.
	if cleanSpokenText("[silent]") != "" || cleanSpokenText(" 【SILENT】 ") != "" || cleanSpokenText("[silent] 好的") != "好的" {
		t.Fatalf("cleanSpokenText silent marker handling mismatch")
	}
	sp.Reset()
	if emitted := sp.Push("[si"); len(emitted) != 0 {
		t.Fatalf("expected partial [si held, got %#v", emitted)
	}
	if emitted := sp.Push("lent]"); len(emitted) != 0 {
		t.Fatalf("expected pure [silent] to emit zero TTS segments, got %#v", emitted)
	}
	if tail := sp.Flush(); tail != "" {
		t.Fatalf("expected pure [silent] Flush() empty, got %q", tail)
	}

	// Whitelisted inline stage cues are stripped from TTS while normal bracketed prose is preserved.
	if gotCue := cleanSpokenText("【开心】今天天气真好呀！[wink] 记得喝水哦～【重要通知】[2026]"); gotCue != "今天天气真好呀！ 记得喝水哦～【重要通知】[2026]" {
		t.Fatalf("unexpected inline stage-cue cleaned text: %q", gotCue)
	}
	if gotASCII := cleanSpokenText("foo[happy][wink]bar"); gotASCII != "foo bar" {
		t.Fatalf("expected ASCII separation across consecutive stage cues, got %q", gotASCII)
	}
	if gotSpace := cleanSpokenText("hello [happy] [wink] world"); gotSpace != "hello world" {
		t.Fatalf("expected duplicate space collapsed around inline stage cues, got %q", gotSpace)
	}
	if gotSilentWithCue := cleanSpokenText("【开心】[silent]"); gotSilentWithCue != "" {
		t.Fatalf("expected cue + [silent] to clean to empty string, got %q", gotSilentWithCue)
	}

	// Partial whitelisted cue holds streaming even past the 58-rune hard split boundary; pure cue emits zero TTS.
	sp.Reset()
	if emitted := sp.Push("【开"); len(emitted) != 0 {
		t.Fatalf("expected partial 【开 held, got %#v", emitted)
	}
	if emitted := sp.Push("心】"); len(emitted) != 0 {
		t.Fatalf("expected pure 【开心】 to emit zero TTS segments, got %#v", emitted)
	}
	if tail := sp.Flush(); tail != "" {
		t.Fatalf("expected pure 【开心】 Flush() empty, got %q", tail)
	}

	sp.Reset()
	// 57-rune prefix before 【开 so rune 58/59 land right inside the unclosed stage cue tag.
	longPrefixBeforeCue := strings.Repeat("今天咱们先一起去前面看看风景然后再慢慢聊聊天吧真不错", 2) + "刚好五十七【开"
	if emitted := sp.Push(longPrefixBeforeCue); len(emitted) != 0 {
		t.Fatalf("expected trailing partial stage cue 【开 to hold hard-flush split, got %#v", emitted)
	}
	partCue := sp.Push("心】太好了！")
	if tail := sp.Flush(); tail != "" {
		partCue = append(partCue, tail)
	}
	joinedCue := strings.Join(partCue, "")
	if strings.Contains(joinedCue, "开心") || strings.Contains(joinedCue, "【") || !strings.Contains(joinedCue, "太好了！") {
		t.Fatalf("expected streamed stage cue stripped cleanly, got %q", joinedCue)
	}
	if hasTrailingPartialStageCue("【重要") || hasTrailingPartialStageCue("[2026") || hasTrailingPartialStageCue("【开心】") {
		t.Fatalf("non-whitelisted or already-closed bracket must not hold streaming")
	}

	// Exhaustive 38-token matrix across full/half/mixed brackets + exact 14 vs 15 inner-rune boundary parity.
	bracketPairs := [][2]string{{"【", "】"}, {"[", "]"}, {"[", "】"}, {"【", "]"}}
	for _, tok := range whitelistedStageCueList {
		for _, pair := range bracketPairs {
			sample := pair[0] + " " + strings.ToUpper(tok) + " " + pair[1] + "正常台词"
			if got := cleanSpokenText(sample); got != "正常台词" {
				t.Fatalf("expected whitelisted cue %q stripped cleanly, got %q", sample, got)
			}
		}
	}
	// 14 inner runes ("   surprised  "): BOTH partial hold and closed strip must agree (zero flicker).
	if !hasTrailingPartialStageCue("[   surprised  ") {
		t.Fatalf("expected 14-inner-rune unclosed whitelisted cue to hold")
	}
	if got := cleanSpokenText("[   surprised  ]hello"); got != "hello" {
		t.Fatalf("expected 14-inner-rune closed whitelisted cue stripped, got %q", got)
	}
	// 15 inner runes ("    surprised  "): NEITHER partial hold NOR closed strip triggers.
	if hasTrailingPartialStageCue("[    surprised  ") {
		t.Fatalf("expected 15-inner-rune unclosed cue not to hold")
	}
	if got := cleanSpokenText("[    surprised  ]hello"); got != "[    surprised  ]hello" {
		t.Fatalf("expected 15-inner-rune bracket preserved to match partial hold cap, got %q", got)
	}
}

func TestTruncateSpokenTextAndFormatInterruptedSpoken(t *testing.T) {
	full := "今天风很轻，我在这儿陪你聊会儿天。"
	// Truncate cleanly at rune boundary.
	got, trunc := TruncateSpokenText(full, 6)
	if !trunc || got != "今天风很轻，" {
		t.Fatalf("expected 6-rune truncation, got text=%q trunc=%v", got, trunc)
	}
	// Zero spoken chars marks truncated with empty prefix.
	got0, trunc0 := TruncateSpokenText(full, 0)
	if !trunc0 || got0 != "" {
		t.Fatalf("expected 0-rune truncation, got text=%q trunc=%v", got0, trunc0)
	}
	// Full playback is not marked truncated.
	gotAll, truncAll := TruncateSpokenText(full, 99)
	if truncAll || gotAll != full {
		t.Fatalf("expected full text non-truncated, got text=%q trunc=%v", gotAll, truncAll)
	}
	// FormatInterruptedSpoken formats partial, zero-char, and idempotent markers cleanly.
	if s := FormatInterruptedSpoken("今天风很轻，"); s != "今天风很轻， [被打断]" {
		t.Fatalf("unexpected partial interrupted format: %q", s)
	}
	if s := FormatInterruptedSpoken("今天风很轻， [被打断]"); s != "今天风很轻， [被打断]" {
		t.Fatalf("expected idempotent interrupted marker, got %q", s)
	}
	if s := FormatInterruptedSpoken(""); s != "[尚未开口即被打断]" {
		t.Fatalf("unexpected empty interrupted format: %q", s)
	}
}

type fakeVoiceSynth struct {
	mu            sync.Mutex
	calls         []string
	delay         time.Duration
	started       chan string
	aborted       atomic.Int32
	interruptHits atomic.Int32
}

func (f *fakeVoiceSynth) InterruptTTS(_ context.Context) bool {
	f.interruptHits.Add(1)
	return true
}

func (f *fakeVoiceSynth) Synthesize(ctx context.Context, text, _, _ string) (tts.SynthesizeResult, string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, text)
	f.mu.Unlock()
	if f.started != nil {
		select {
		case f.started <- text:
		default:
		}
	}
	if f.delay > 0 {
		timer := time.NewTimer(f.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			f.aborted.Add(1)
			return tts.SynthesizeResult{}, "local", ctx.Err()
		case <-timer.C:
		}
	}
	return tts.SynthesizeResult{
		Audio:           []byte("WAV:" + text),
		MimeType:        "audio/wav",
		SampleRate:      24000,
		AudioDurationMS: 800,
	}, "local", nil
}

func TestVoicePipelineOrderedPlaybackAndBargeInInterrupt(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// 1. Ordered synthesis through EndText emits sequential chunks ending with Final=true.
	fastSynth := &fakeVoiceSynth{}
	pipe := NewVoicePipeline(fastSynth, logger)
	defer pipe.Shutdown()

	var (
		mu     sync.Mutex
		chunks []VoiceAudioChunk
		doneCh = make(chan struct{})
	)
	pipe.BeginTurn(context.Background(), "turn-1", "zh", func(c VoiceAudioChunk) {
		mu.Lock()
		chunks = append(chunks, c)
		isFinal := c.Final
		mu.Unlock()
		if isFinal {
			close(doneCh)
		}
	}, nil)
	pipe.FeedDelta("turn-1", "第一句超过三十二个字的完整口语播报内容，确保能在句号处自然切分成第一段。")
	pipe.FeedDelta("turn-1", "第二句接着播报出来作为收尾！")
	pipe.EndText("turn-1")

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for final audio chunk")
	}
	mu.Lock()
	if len(chunks) != 2 || chunks[0].Seq != 1 || chunks[1].Seq != 2 || !chunks[1].Final {
		t.Fatalf("unexpected chunk sequence: %+v", chunks)
	}
	mu.Unlock()

	// 2. Barge-in Interrupt immediately cancels in-flight TTS ctx and drops all queued sentences.
	slowSynth := &fakeVoiceSynth{
		delay:   5 * time.Second,
		started: make(chan string, 4),
	}
	bargePipe := NewVoicePipeline(slowSynth, logger)
	defer bargePipe.Shutdown()

	var leakedChunks atomic.Int32
	bargePipe.BeginTurn(context.Background(), "turn-2", "zh", func(_ VoiceAudioChunk) {
		leakedChunks.Add(1)
	}, nil)
	bargePipe.FeedDelta("turn-2", "正在播报的第一句完整长话，字数超过三十二个字以便立刻进入合音队列。")
	bargePipe.FeedDelta("turn-2", "排队的第二句也超过三十六个字用来保证会留在待合音队列里并且绝不能播。")
	bargePipe.FeedDelta("turn-2", "排队的第三句也必须丢弃。")
	bargePipe.EndText("turn-2")

	select {
	case <-slowSynth.started:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for first sentence synthesis to start")
	}

	if !bargePipe.Interrupt() {
		t.Fatalf("expected Interrupt() to return true for active turn")
	}
	if slowSynth.interruptHits.Load() < 1 {
		t.Fatalf("expected VoicePipeline.Interrupt to forward GPU-level InterruptTTS, hits=%d", slowSynth.interruptHits.Load())
	}
	// Even when pipeline itself is idle, Interrupt() still forwards to InterruptTTS and reflects true if sidecar had active TTS.
	if !bargePipe.Interrupt() {
		t.Fatalf("expected Interrupt() to return true when downstream voiceTTSInterrupter reports interrupted")
	}

	deadline := time.Now().Add(2 * time.Second)
	for slowSynth.aborted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if slowSynth.aborted.Load() != 1 {
		t.Fatalf("expected in-flight TTS context cancelled immediately, aborted=%d", slowSynth.aborted.Load())
	}
	if leakedChunks.Load() != 0 {
		t.Fatalf("expected zero chunks emitted after interrupt, got %d", leakedChunks.Load())
	}
	slowSynth.mu.Lock()
	callCount := len(slowSynth.calls)
	slowSynth.mu.Unlock()
	if callCount != 1 {
		t.Fatalf("expected queued sentences dropped without synthesis, calls=%d", callCount)
	}
}

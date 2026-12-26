package engine

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"muxiaokui-companion/internal/provider/tts"
)

const sentenceQueueCapacity = 32

// VoiceSynthesizer is the narrow TTS routing surface required by VoicePipeline.
type VoiceSynthesizer interface {
	Synthesize(ctx context.Context, text, language, voiceOverride string) (tts.SynthesizeResult, string, error)
}

// voiceTTSInterrupter is an optional narrow capability implemented by sensory.Service
// so VoicePipeline.Interrupt() also aborts active HTTP/GPU TTS synthesis atomically.
type voiceTTSInterrupter interface {
	InterruptTTS(ctx context.Context) bool
}

// VoiceInterrupter allows ChatService cancellation to abort in-flight speech synthesis atomically.
type VoiceInterrupter interface {
	Interrupt() bool
}

// VoiceAudioChunk represents one synthesized sentence ready for ordered playback or lip-sync streaming.
type VoiceAudioChunk struct {
	TurnID     string
	Seq        int
	Text       string
	Audio      []byte
	MimeType   string
	SampleRate int
	DurationMS int64
	Final      bool
}

type voiceTurn struct {
	id        string
	requestID string
	gen       uint64
	language  string
	ctx      context.Context
	cancel   context.CancelFunc
	splitter *SentenceSplitter
	qMu       sync.Mutex
	pending   []string
	closed    bool
	preempted bool
	notifyCh  chan struct{}
	onChunk  func(VoiceAudioChunk)
	onError  func(error)
}

func (t *voiceTurn) signal() {
	select {
	case t.notifyCh <- struct{}{}:
	default:
	}
}

func (t *voiceTurn) feedAndEnqueue(delta string, logger *slog.Logger) {
	t.qMu.Lock()
	if t.closed || t.ctx.Err() != nil {
		t.qMu.Unlock()
		return
	}
	sentences := t.splitter.Push(delta)
	added := false
	dropped := 0
	for _, s := range sentences {
		if s == "" {
			continue
		}
		if len(t.pending) < sentenceQueueCapacity {
			t.pending = append(t.pending, s)
			added = true
		} else {
			dropped++
		}
	}
	t.qMu.Unlock()
	if dropped > 0 && logger != nil {
		logger.Warn("voice pipeline sentence queue full, dropped sentences", "turnId", t.id, "requestId", t.requestID, "dropped", dropped)
	}
	if added {
		t.signal()
	}
}

func (t *voiceTurn) flushAndClose(logger *slog.Logger) {
	t.qMu.Lock()
	dropped := false
	if !t.closed {
		tail := t.splitter.Flush()
		if tail != "" && t.ctx.Err() == nil {
			if len(t.pending) < sentenceQueueCapacity {
				t.pending = append(t.pending, tail)
			} else {
				dropped = true
			}
		}
		t.closed = true
	}
	t.qMu.Unlock()
	if dropped && logger != nil {
		logger.Warn("voice pipeline sentence queue full on flush, dropped tail sentence", "turnId", t.id, "requestId", t.requestID)
	}
	t.signal()
}

func (t *voiceTurn) abort() {
	t.qMu.Lock()
	t.pending = nil
	t.closed = true
	t.qMu.Unlock()
	t.cancel()
	t.signal()
}

func (t *voiceTurn) abortAsPreempted() {
	t.qMu.Lock()
	t.preempted = true
	t.qMu.Unlock()
	t.abort()
}

func (t *voiceTurn) isPreempted() bool {
	t.qMu.Lock()
	defer t.qMu.Unlock()
	return t.preempted
}

func (t *voiceTurn) popNext() (sentence string, hasItem bool, done bool) {
	t.qMu.Lock()
	defer t.qMu.Unlock()
	if t.ctx.Err() != nil {
		t.pending = nil
		return "", false, true
	}
	if len(t.pending) > 0 {
		sentence = t.pending[0]
		t.pending = t.pending[1:]
		return sentence, true, false
	}
	if t.closed {
		return "", false, true
	}
	return "", false, false
}

func (t *voiceTurn) isDrainedAndClosed() bool {
	t.qMu.Lock()
	defer t.qMu.Unlock()
	return t.closed && len(t.pending) == 0
}

// VoicePipeline orchestrates sentence-level streaming TTS synthesis with immediate Barge-in cancellation.
type VoicePipeline struct {
	synth  VoiceSynthesizer
	logger *slog.Logger

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup
	shutOnce   sync.Once

	mu           sync.Mutex
	shuttingDown bool
	gen          uint64
	active       *voiceTurn
}

func NewVoicePipeline(synth VoiceSynthesizer, logger *slog.Logger) *VoicePipeline {
	if logger == nil {
		logger = slog.Default()
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &VoicePipeline{
		synth:      synth,
		logger:     logger,
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
	}
}

// BeginTurn starts a new cancellable streaming voice turn, automatically interrupting any prior turn.
func (p *VoicePipeline) BeginTurn(
	parentCtx context.Context,
	turnID string,
	language string,
	onChunk func(VoiceAudioChunk),
	onError func(error),
) bool {
	if p.synth == nil {
		return false
	}
	if parentCtx == nil {
		parentCtx = p.baseCtx
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		turnID = "turn"
	}
	if strings.TrimSpace(language) == "" {
		language = "zh"
	}

	p.mu.Lock()
	if p.shuttingDown {
		p.mu.Unlock()
		return false
	}
	prev := p.active
	p.gen++
	gen := p.gen

	turnCtx, cancel := context.WithCancel(p.baseCtx)
	if parentCtx != p.baseCtx {
		stopParentWatch := context.AfterFunc(parentCtx, cancel)
		origCancel := cancel
		cancel = func() {
			stopParentWatch()
			origCancel()
		}
	}
	turn := &voiceTurn{
		id:        turnID,
		requestID: requestIDFromContext(parentCtx),
		gen:       gen,
		language:  language,
		ctx:       turnCtx,
		cancel:    cancel,
		splitter:  NewSentenceSplitter(),
		notifyCh:  make(chan struct{}, 1),
		onChunk:   onChunk,
		onError:   onError,
	}
	p.active = turn
	p.wg.Add(1)
	p.mu.Unlock()

	if prev != nil {
		prev.abortAsPreempted()
		p.logger.Info("voice turn preempted", "turnId", prev.id, "requestId", prev.requestID, "nextTurnId", turn.id, "nextRequestId", turn.requestID)
	}
	p.logger.Info("voice turn started", "turnId", turn.id, "requestId", turn.requestID, "language", turn.language, "gen", turn.gen)

	go p.runTurnConsumer(turn)
	return true
}

// FeedDelta appends streaming text into the active turn and enqueues any completed sentences atomically.
func (p *VoicePipeline) FeedDelta(turnID, delta string) {
	if delta == "" {
		return
	}
	p.mu.Lock()
	turn := p.active
	if turn == nil || turn.id != turnID || turn.ctx.Err() != nil {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()

	turn.feedAndEnqueue(delta, p.logger)
}

// EndText flushes any trailing sentence fragment and signals the turn consumer to finish naturally.
func (p *VoicePipeline) EndText(turnID string) {
	p.mu.Lock()
	turn := p.active
	if turn == nil || turn.id != turnID {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()

	turn.flushAndClose(p.logger)
}

// Interrupt implements Barge-in: immediately cancels any in-flight TTS request, discards queued sentences,
// and signals the underlying TTS synthesizer (if interrupt-capable) to abort GPU synthesis without starting stopped sidecars.
func (p *VoicePipeline) Interrupt() bool {
	p.mu.Lock()
	turn := p.active
	if turn != nil {
		p.gen++
		p.active = nil
	}
	p.mu.Unlock()

	interrupted := false
	if turn != nil {
		turn.abort()
		interrupted = true
	}
	if ti, ok := p.synth.(voiceTTSInterrupter); ok && ti.InterruptTTS(p.baseCtx) {
		interrupted = true
	}
	if turn != nil {
		p.logger.Info("voice turn interrupted", "turnId", turn.id, "requestId", turn.requestID, "interrupted", interrupted)
	} else if interrupted {
		p.logger.Info("voice tts interrupted without active turn")
	}
	return interrupted
}

// Shutdown permanently terminates active voice synthesis and waits for background workers to exit.
func (p *VoicePipeline) Shutdown() {
	p.shutOnce.Do(func() {
		p.mu.Lock()
		p.shuttingDown = true
		turn := p.active
		p.active = nil
		p.gen++
		p.mu.Unlock()

		if turn != nil {
			turn.abort()
			p.logger.Info("voice turn aborted on shutdown", "turnId", turn.id, "requestId", turn.requestID)
		}
		p.baseCancel()
		p.wg.Wait()
	})
}

func (p *VoicePipeline) runTurnConsumer(turn *voiceTurn) {
	seq := 0
	outcome := "cancelled"
	defer p.wg.Done()
	defer turn.cancel()
	defer func() {
		if turn.isPreempted() {
			outcome = "superseded"
		}
		p.mu.Lock()
		if p.active == turn {
			p.active = nil
		}
		p.mu.Unlock()
		p.logger.Info("voice turn finished", "turnId", turn.id, "requestId", turn.requestID, "outcome", outcome, "chunks", seq)
	}()

	for {
		sentence, hasItem, done := turn.popNext()
		if done {
			if turn.ctx.Err() == nil {
				outcome = "completed"
			}
			return
		}
		if !hasItem {
			select {
			case <-turn.ctx.Done():
				return
			case <-turn.notifyCh:
				continue
			}
		}
		res, _, err := p.synth.Synthesize(turn.ctx, sentence, turn.language, "")
		if err != nil {
			if turn.ctx.Err() != nil {
				return
			}
			p.logger.Warn("voice pipeline sentence synthesis failed", "turnId", turn.id, "requestId", turn.requestID, "seq", seq, "error", err)
			if turn.onError != nil {
				turn.onError(err)
			}
			continue
		}
		if turn.ctx.Err() != nil || !p.isCurrentGen(turn.gen) {
			if turn.ctx.Err() == nil {
				outcome = "superseded"
			}
			return
		}
		isFinal := turn.isDrainedAndClosed()
		seq++
		if turn.onChunk != nil {
			turn.onChunk(VoiceAudioChunk{
				TurnID:     turn.id,
				Seq:        seq,
				Text:       sentence,
				Audio:      res.Audio,
				MimeType:   res.MimeType,
				SampleRate: res.SampleRate,
				DurationMS: res.AudioDurationMS,
				Final:      isFinal,
			})
		}
	}
}

func (p *VoicePipeline) isCurrentGen(gen uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gen == gen
}

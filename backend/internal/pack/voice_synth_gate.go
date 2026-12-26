package pack

import (
	"fmt"
	"strings"
	"sync"
)

// voiceSynthGate serializes concurrent voice-pack synthesis per pack ID under its own leaf Mutex,
// independent of Loader.mu. Release callbacks are idempotent via sync.Once so duplicate calls
// never evict a subsequent synthesis job for the same pack.
type voiceSynthGate struct {
	mu     sync.Mutex
	active map[string]struct{}
}

func newVoiceSynthGate() *voiceSynthGate {
	return &voiceSynthGate{
		active: make(map[string]struct{}),
	}
}

func (g *voiceSynthGate) Acquire(packID string) (func(), error) {
	key := strings.ToLower(strings.TrimSpace(packID))
	g.mu.Lock()
	if g.active == nil {
		g.active = make(map[string]struct{})
	}
	if _, busy := g.active[key]; busy {
		g.mu.Unlock()
		return nil, fmt.Errorf("%w: 角色包 %s 正在合成语音，请等待当前任务完成", ErrVoicePackSynthBusy, packID)
	}
	g.active[key] = struct{}{}
	g.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			delete(g.active, key)
			g.mu.Unlock()
		})
	}, nil
}

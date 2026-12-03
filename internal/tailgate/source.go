package tailgate

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// FrameSink receives verified stream frames. *Mirror implements it.
type FrameSink interface {
	ApplyFrame(topic string, data json.RawMessage) error
	StreamOpened(pingMs int)
	StreamClosed(err error)
}

// Source runs one stream connection until it ends and returns why. The
// signed SSE client (stream.go) implements it; FakeSource scripts it.
type Source interface {
	Run(ctx context.Context, sink FrameSink) error
}

// Backoff is the wait before reconnect attempt n (0-based): 1, 2, 5, 10 s,
// then 10 s.
func Backoff(n int) time.Duration {
	steps := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second}
	if n < 0 {
		n = 0
	}
	if n >= len(steps) {
		return steps[len(steps)-1]
	}
	return steps[n]
}

// FakeFrame is one scripted frame.
type FakeFrame struct {
	Topic string
	Data  json.RawMessage
}

// FakeSource replays Frames into the sink on each Run, then either blocks
// until ctx is done (Block) or returns Err.
type FakeSource struct {
	Frames []FakeFrame
	PingMs int
	Err    error
	Block  bool

	mu   sync.Mutex
	runs int
}

// Runs reports how many times Run was called.
func (f *FakeSource) Runs() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs
}

func (f *FakeSource) Run(ctx context.Context, sink FrameSink) error {
	f.mu.Lock()
	f.runs++
	frames := append([]FakeFrame(nil), f.Frames...)
	f.mu.Unlock()

	sink.StreamOpened(f.PingMs)
	for _, fr := range frames {
		if err := sink.ApplyFrame(fr.Topic, fr.Data); err != nil {
			sink.StreamClosed(err)
			return err
		}
	}
	err := f.Err
	if f.Block {
		<-ctx.Done()
		err = ctx.Err()
	}
	sink.StreamClosed(err)
	return err
}

package tailgate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

// The live stream (apps.md §6.2): a signed GET opens Server-Sent Events;
// every frame carries a MAC bound to that request's MAC and a seq that
// must be exactly one more than the last (the hello is 1). A frame that
// fails either means the stream can't be trusted: it is dropped, the
// stream closed and the service reconnects for a fresh hello.

var (
	// ErrFrameSeq: a frame's seq is not exactly last+1 (gap or replay), or
	// the stream did not start with hello at seq 1.
	ErrFrameSeq = errors.New("tailgate: stream frame out of sequence")
	// ErrStreamIdle: no frame for 3 × ping; the stream is closed so the
	// service reconnects.
	ErrStreamIdle = errors.New("tailgate: stream went quiet")
	// ErrStreamClosed: Tailgate ended the stream.
	ErrStreamClosed = errors.New("tailgate: stream closed")
	// ErrTransportMoved: a frame (the hello's or a link frame's link
	// facts) changed the link's transport from the one this stream was
	// opened on; the stream is closed so the service reconnects on the new
	// base URL with that transport's ping (apps.md §9.2).
	ErrTransportMoved = errors.New("tailgate: the link's transport changed; reconnecting on the new port")
)

// maxFrameLine caps one SSE line (a 60-role hello is ~20 KiB; apps read up
// to 1 MiB).
const maxFrameLine = 1 << 20

// StreamIdleTimeout is how long a stream may stay silent before it is
// closed and reopened: 3 × ping (the "reconnecting" threshold).
func StreamIdleTimeout(pingMs int) time.Duration {
	if pingMs <= 0 {
		pingMs = 1000
	}
	return 3 * time.Duration(pingMs) * time.Millisecond
}

// rttSink is a FrameSink that also keeps the link's round trip (Mirror).
type rttSink interface{ SetRTT(ms int) }

// StreamSource is the signed SSE client; it implements Source. Each Run is
// one connection with a new signed request.
type StreamSource struct {
	Client *Client
	// Idle overrides StreamIdleTimeout (tests).
	Idle func(pingMs int) time.Duration
}

func (s *StreamSource) idle(pingMs int) time.Duration {
	if s.Idle != nil {
		return s.Idle(pingMs)
	}
	return StreamIdleTimeout(pingMs)
}

// Run opens one stream and feeds verified frames to sink until the stream
// ends, ctx is done, a frame fails verification, or it goes idle.
func (s *StreamSource) Run(ctx context.Context, sink FrameSink) (err error) {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ping := StreamPing(s.Client.Plain())
	start := time.Now()
	conn, err := s.Client.OpenStream(sctx, ping)
	if err == nil && StreamPing(conn.Plain) != ping {
		// A 426 moved the link to TLS while opening: reopen with the
		// TLS ping rather than keep the plain one until the next drop.
		conn.Body.Close()
		ping = StreamPing(conn.Plain)
		start = time.Now()
		conn, err = s.Client.OpenStream(sctx, ping)
	}
	rtt := int((time.Since(start) + time.Millisecond - 1) / time.Millisecond)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	defer conn.Body.Close()
	sink.StreamOpened(ping * 1000)
	if r, ok := sink.(rttSink); ok {
		// The signed open is a round trip: the linked view shows it
		// without waiting for "Check now".
		r.SetRTT(max(rtt, 1))
	}
	defer func() { sink.StreamClosed(err) }()

	var idleFired atomic.Bool
	idleFor := s.idle(ping * 1000)
	watchdog := time.AfterFunc(idleFor, func() { idleFired.Store(true); cancel() })
	defer watchdog.Stop()

	onLine := func(helloPingMs int) {
		if helloPingMs > 0 {
			idleFor = s.idle(helloPingMs)
		}
		watchdog.Reset(idleFor)
	}
	guard := &transportGuard{FrameSink: sink, client: s.Client, plain: conn.Plain}
	err = readFrames(conn.Body, s.Client.key(), conn.ReqMAC, guard, onLine)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case idleFired.Load():
		return ErrStreamIdle
	}
	return err
}

// transportGuard ends the stream when an applied frame moved the link to
// the other transport. Tailgate closes the stream on a transport change,
// but it may do so before any link frame, so the reconnect can open on the
// old base URL with the old flags; the hello then says where the link is.
type transportGuard struct {
	FrameSink
	client *Client
	plain  bool
}

func (g *transportGuard) ApplyFrame(topic string, data json.RawMessage) error {
	if err := g.FrameSink.ApplyFrame(topic, data); err != nil {
		return err
	}
	if g.client.Plain() != g.plain {
		return ErrTransportMoved
	}
	return nil
}

// readFrames reads SSE from r and applies each verified frame to sink.
// onLine (may be nil) is called for every line read (liveness) and with
// the hello's ping_ms. It always returns a non-nil error; a clean end of
// the stream is ErrStreamClosed.
func readFrames(r io.Reader, linkKey, reqMAC []byte, sink FrameSink, onLine func(helloPingMs int)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var last int64
	var event string
	var data []byte
	haveData := false
	for {
		line, err := readLine(br)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return ErrStreamClosed
			}
			return err
		}
		if onLine != nil {
			onLine(0)
		}
		switch {
		case len(line) == 0:
			if !haveData {
				event = ""
				continue
			}
			fr, ping, err := checkFrame(linkKey, reqMAC, last, event, data)
			if err != nil {
				return err
			}
			last = fr.Seq
			if ping > 0 && onLine != nil {
				onLine(ping)
			}
			if err := sink.ApplyFrame(fr.Topic, fr.Data); err != nil {
				return err
			}
			event, data, haveData = "", nil, false
		case line[0] == ':':
			// comment
		default:
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "event":
				event = string(value)
			case "data":
				if haveData {
					data = append(data, '\n')
				}
				data = append(data, value...)
				haveData = true
			}
		}
	}
}

// checkFrame parses and verifies one frame: MAC, then seq, then that the
// stream opens with hello. It returns the hello's ping_ms when it is one.
func checkFrame(linkKey, reqMAC []byte, last int64, event string, data []byte) (Frame, int, error) {
	fr, err := ParseFrameLine(data)
	if err != nil {
		return fr, 0, err
	}
	if err := VerifyFrame(linkKey, reqMAC, fr.Seq, fr.Topic, fr.Data, fr.MAC); err != nil {
		return fr, 0, err
	}
	if !FrameSeqOK(last, fr.Seq) {
		return fr, 0, fmt.Errorf("%w: got %d after %d", ErrFrameSeq, fr.Seq, last)
	}
	if (fr.Seq == 1) != (fr.Topic == TopicHello) {
		return fr, 0, fmt.Errorf("%w: %s at seq %d", ErrFrameSeq, fr.Topic, fr.Seq)
	}
	if event != "" && event != fr.Topic {
		return fr, 0, fmt.Errorf("tailgate: frame topic %q under event %q", fr.Topic, event)
	}
	ping := 0
	if fr.Topic == TopicHello {
		var h struct {
			PingMs int `json:"ping_ms"`
		}
		if json.Unmarshal(fr.Data, &h) == nil {
			ping = h.PingMs
		}
	}
	return fr, ping, nil
}

// readLine reads one line without its \n or \r\n, capped at maxFrameLine.
func readLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > maxFrameLine {
			return nil, fmt.Errorf("tailgate: stream line over %d bytes", maxFrameLine)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(line) > 0 && errors.Is(err, io.EOF) {
			// A last line without a newline ends nothing: treat as EOF.
			return nil, io.EOF
		}
		return nil, err
	}
	line = bytes.TrimSuffix(line, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	return line, nil
}

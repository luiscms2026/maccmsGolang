package sse

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"
)

// SubscriptionSource is one SSE connection's live event source. The hub loop
// pulls batches from it; production uses Valkey Pub/Sub, tests inject a
// scripted source. Poll semantics (mirroring v11 SubscriptionSource):
//
//	(nil, nil)     — the source is exhausted/closed; end the response.
//	([]Event{}, nil) — no events within the deadline; the hub decides heartbeat.
//	(events, nil)  — one or more events arrived.
type SubscriptionSource interface {
	Poll(ctx context.Context) ([]Event, error)
	Close() error
}

// SubscriptionSourceFactory opens a source for a connection's channel set.
type SubscriptionSourceFactory interface {
	Open(channels []string) (SubscriptionSource, error)
}

// StreamRequest is the per-connection input for SseHub.Stream. The HTTP adapter
// fills it: Channels from the `?channels=` query, CurrentUserID from the
// `Authorization: Bearer` token (nil = guest), LastEventID from the
// `Last-Event-ID` header (nil = first connection), TraceID and Config from the
// request/app config.
type StreamRequest struct {
	Channels      []string
	CurrentUserID *int64 // nil = anonymous guest
	LastEventID   *int64 // nil = first connection (no replay)
	TraceID       string
	Config        Config
}

// SseHub is one SSE connection's complete lifecycle: channel authorization →
// connection-slot lease → Last-Event-ID replay → heartbeat/live loop → slot
// release. It holds no cross-request state; two Hub instances only ever see
// each other through the Store (replay window + Pub/Sub + lease set), which is
// exactly the "events must not live in single-node process memory" requirement.
type SseHub struct {
	store     Store
	window    *EventWindow
	limiter   *SseConnectionLimiter
	sources   SubscriptionSourceFactory
	now       func() int64
	newConnID func() string
}

// NewHub returns a hub bound to store (per-node scope via node) and the given
// subscription source factory. The default clock is the wall clock; tests in
// this package may override hub.now / hub.newConnID for determinism.
func NewHub(store Store, node string, sources SubscriptionSourceFactory) *SseHub {
	return &SseHub{
		store:     store,
		window:    NewWindow(store),
		limiter:   NewLimiter(store, node),
		sources:   sources,
		now:       func() int64 { return time.Now().Unix() },
		newConnID: newRandomConnID,
	}
}

// Stream runs one connection to completion (client disconnect, lifetime cap or
// an error). It writes SSE frames to sink and returns a nil error for a clean
// end, or an *Error whose code the HTTP adapter maps 1:1.
func (h *SseHub) Stream(ctx context.Context, req StreamRequest, sink Sink) error {
	cfg := req.Config
	if !cfg.Enabled {
		return &Error{Code: CodeSSEDisabled}
	}

	if err := h.authorizeChannels(req.Channels, req.CurrentUserID); err != nil {
		return err
	}

	maxConns := int64(cfg.MaxConnections)
	heartbeatSec := int64(cfg.HeartbeatSec)
	maxLifetimeSec := int64(cfg.MaxLifetimeSec)

	// Lease length: 3 heartbeat intervals (min 30s) — as long as heartbeats
	// keep flowing the lease never expires; after an abnormal exit the slot is
	// reclaimed within ~3 heartbeat intervals by the next sweep.
	leaseTTL := heartbeatSec * 3
	if leaseTTL < 30 {
		leaseTTL = 30
	}

	connID := h.newConnID()
	now := h.now()

	ok, err := h.limiter.Acquire(ctx, connID, leaseTTL, now, maxConns)
	if err != nil {
		return err
	}
	if !ok {
		return &Error{Code: CodeSSEConnectionLimitExceeded}
	}
	// Release on every exit path (normal end or error). A kill -9 never reaches
	// this; the lease expiry sweep reclaims the slot then.
	defer func() { _ = h.limiter.Release(ctx, connID) }()

	// Resolve replay frames before committing the 200 response headers, matching
	// v11 SseHub::stream(): a Valkey failure here must surface as
	// dependency_unavailable (503), which is impossible once headers are sent.
	var frames [][]byte
	if req.LastEventID != nil {
		var err error
		frames, err = h.replayFrames(ctx, req.Channels, *req.LastEventID)
		if err != nil {
			return err
		}
	}

	headers := map[string]string{
		"Content-Type":      "text/event-stream; charset=utf-8",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
		"X-Trace-Id":        req.TraceID,
	}
	if err := sink.Start(200, headers); err != nil {
		return err
	}

	for _, f := range frames {
		if err := sink.Write(f); err != nil {
			return err
		}
	}

	h.loop(ctx, req.Channels, connID, leaseTTL, heartbeatSec, maxLifetimeSec, sink)
	return nil
}

// authorizeChannels validates the channel set and enforces personal-channel
// ownership, mirroring SseHub::authorizeChannels(): zero or >16 channels is
// validation_failed, any malformed channel is validation_failed, and a personal
// channel whose owner does not match the authenticated user (or an anonymous
// subscription) is forbidden.
func (h *SseHub) authorizeChannels(channels []string, currentUserID *int64) error {
	if len(channels) == 0 || len(channels) > MaxChannelsPerConnection {
		return &Error{Code: CodeValidationFailed}
	}
	for _, ch := range channels {
		if !Registry.IsValidChannelFormat(ch) {
			return &Error{Code: CodeValidationFailed}
		}
		if Registry.IsPersonalChannel(ch) {
			owner, ok := Registry.PersonalChannelOwnerID(ch)
			if !ok || currentUserID == nil || owner != *currentUserID {
				return &Error{Code: CodeForbidden}
			}
		}
	}
	return nil
}

// replayFrames builds the Last-Event-ID replay frames for all channels: the
// in-window events with id > lastEventID (ascending), and, for each channel
// whose replay point has rolled out of the window, a trailing
// system.resync_required marker.
func (h *SseHub) replayFrames(ctx context.Context, channels []string, lastEventID int64) ([][]byte, error) {
	frames := make([][]byte, 0)
	for _, ch := range channels {
		result, err := h.window.Since(ctx, ch, lastEventID)
		if err != nil {
			return nil, err
		}
		for _, ev := range result.Events {
			frames = append(frames, frame(ev))
		}
		if result.ResyncRequired {
			markerID := lastEventID
			if len(result.Events) > 0 {
				markerID = result.Events[len(result.Events)-1].ID
			}
			marker := Event{
				ID:      markerID,
				Channel: ch,
				Type:    EventTypeResyncRequired,
				Data:    map[string]any{"channel": ch},
			}
			frames = append(frames, frame(marker))
		}
	}
	return frames, nil
}

// loop is the live phase: pull event batches, write frames, emit heartbeats,
// renew the slot lease, and stop at the lifetime cap or client disconnect.
func (h *SseHub) loop(ctx context.Context, channels []string, connID string, leaseTTL, heartbeatSec, maxLifetimeSec int64, sink Sink) {
	source, err := h.sources.Open(channels)
	if err != nil {
		return
	}
	defer source.Close()

	start := h.now()
	lastActivity := start

	for {
		now := h.now()
		if now-start >= maxLifetimeSec {
			return
		}
		if ctx.Err() != nil {
			return
		}

		pollCtx, cancel := context.WithTimeout(ctx, time.Duration(heartbeatSec)*time.Second)
		events, perr := source.Poll(pollCtx)
		cancel()
		if perr != nil {
			return
		}
		if events == nil {
			return // source exhausted
		}

		if len(events) > 0 {
			for _, ev := range events {
				if err := sink.Write(frame(ev)); err != nil {
					return
				}
			}
			lastActivity = h.now()
		} else if h.now()-lastActivity >= heartbeatSec {
			if err := sink.Write([]byte(heartbeatFrame)); err != nil {
				return
			}
			lastActivity = h.now()
		}

		if err := h.limiter.Renew(ctx, connID, leaseTTL, h.now()); err != nil {
			return
		}
	}
}

// newRandomConnID returns a fresh 16-byte random hex connection id (32 chars),
// mirroring v11's bin2hex(random_bytes(16)).
func newRandomConnID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

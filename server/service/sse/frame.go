package sse

import (
	"fmt"
)

// heartbeatFrame is the SSE comment-line heartbeat. It carries no id/event/data,
// consumes no event id and never enters Last-Event-ID, so it cannot disturb
// replay. It is sent immediately on connect (so the response headers flush even
// before the first real event) and again whenever no real event has arrived for
// heartbeat_sec.
const heartbeatFrame = ": hb\n\n"

// frame renders one event as a standard SSE frame, mirroring SseHub::frame():
//
//	id: <id>\n
//	event: <type>\n
//	data: <json>\n
//	\n
func frame(ev Event) []byte {
	data, err := marshalJSON(ev.Data)
	if err != nil {
		// A map[string]any payload is always marshalable; this branch is a
		// defensive fallback only.
		data = []byte("null")
	}
	return []byte(fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, data))
}

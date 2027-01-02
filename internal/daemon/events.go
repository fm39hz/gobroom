package daemon

import (
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
)

// eventPause is the shortest time between two events of one stream. Changes in
// between are merged, so a busy daemon costs a frontend a few reads a second.
const eventPause = 500 * time.Millisecond

// eventHub tells streams what changed. Publishing runs on request paths: it
// takes no exclusive lock, never waits for a reader and allocates nothing.
type eventHub struct {
	mu      sync.RWMutex
	streams map[*eventStream]struct{}
}

type eventStream struct {
	pending atomic.Uint32 // one bit for each entry of control.Topics
	wake    chan struct{}
}

var topicBits = func() map[control.Topic]uint32 {
	bits := make(map[control.Topic]uint32, len(control.Topics))
	for index, topic := range control.Topics {
		bits[topic] = 1 << index
	}
	return bits
}()

func (h *eventHub) publish(topics ...control.Topic) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.streams) == 0 {
		return
	}
	var bits uint32
	for _, topic := range topics {
		bits |= topicBits[topic]
	}
	if bits == 0 {
		return
	}
	for stream := range h.streams {
		stream.pending.Or(bits)
		select {
		case stream.wake <- struct{}{}:
		default: // already awake; it will read the merged bits
		}
	}
}

func (h *eventHub) open() *eventStream {
	stream := &eventStream{wake: make(chan struct{}, 1)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.streams == nil {
		h.streams = map[*eventStream]struct{}{}
	}
	h.streams[stream] = struct{}{}
	return stream
}

func (h *eventHub) close(stream *eventStream) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.streams, stream)
}

// take returns the changes since the last call.
func (s *eventStream) take() control.Event {
	bits := s.pending.Swap(0)
	event := control.Event{}
	for index, topic := range control.Topics {
		if bits&(1<<index) != 0 {
			event.Topics = append(event.Topics, topic)
		}
	}
	return event
}

// serveEvents is served on the daemon's private socket only.
func (d *Daemon) serveEvents(writer http.ResponseWriter, request *http.Request) {
	stream := d.events.open()
	defer d.events.close(stream)
	writer.Header().Set("Content-Type", "application/x-ndjson")
	encoder, flusher := json.NewEncoder(writer), http.NewResponseController(writer)
	send := func(event control.Event) bool {
		return encoder.Encode(event) == nil && flusher.Flush() == nil
	}
	if !send(control.Event{Topics: control.Topics}) {
		return
	}
	pause := time.NewTimer(0)
	defer pause.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case <-stream.wake:
		}
		select {
		case <-request.Context().Done():
			return
		case <-pause.C:
		}
		// Changes that arrived during the pause may have been taken already.
		if event := stream.take(); len(event.Topics) > 0 && !send(event) {
			return
		}
		pause.Reset(eventPause)
	}
}

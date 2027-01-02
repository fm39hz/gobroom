package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
)

// EventsPath streams change notices, one JSON Event per line.
const EventsPath = EndpointPath + "/events"

// Topic names a part of the daemon's state that a frontend can read.
type Topic string

const (
	TopicStatus     Topic = "status"
	TopicProviders  Topic = "providers"
	TopicModels     Topic = "models"     // upstream routes of each provider
	TopicPhysical   Topic = "physical"   // Physical models and their sources
	TopicCombos     Topic = "combos"     // Combo models
	TopicStandings  Topic = "standings"  // ability, cost and pins of Physical models
	TopicTransforms Topic = "transforms" // transform bindings
	TopicHealth     Topic = "health"
	TopicQuota      Topic = "quota"
	TopicUsage      Topic = "usage"
	TopicLogs       Topic = "logs"
	TopicSetup      Topic = "setup" // a sign-in or its activation moved on
)

// Topics lists every topic.
var Topics = []Topic{
	TopicStatus, TopicProviders, TopicModels, TopicPhysical, TopicCombos, TopicStandings,
	TopicTransforms, TopicHealth, TopicQuota, TopicUsage, TopicLogs, TopicSetup,
}

// Event says which parts of the state changed since the previous event of the
// same stream. It carries no data: a frontend reads what it shows, so a missed
// or merged event never leaves it with a wrong copy. The first event of a
// stream names every topic.
type Event struct {
	Topics []Topic `json:"topics"`
}

// EventStream is one subscription. Close it to end a pending Next.
type EventStream struct {
	body    io.ReadCloser
	decoder *json.Decoder
	cancel  context.CancelFunc
}

// Events subscribes to change notices over the daemon's socket.
func Events(ctx context.Context, path string) (*EventStream, error) {
	ctx, cancel := context.WithCancel(ctx)
	var dialer net.Dialer
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", path)
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://gobroom.local"+EventsPath, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		cancel()
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		cancel()
		return nil, fmt.Errorf("event stream: HTTP status %d", response.StatusCode)
	}
	return &EventStream{body: response.Body, decoder: json.NewDecoder(response.Body), cancel: cancel}, nil
}

// Next waits for the next change.
func (s *EventStream) Next() (Event, error) {
	var event Event
	err := s.decoder.Decode(&event)
	if errors.Is(err, io.EOF) {
		err = errors.New("the daemon closed the event stream")
	}
	return event, err
}

func (s *EventStream) Close() {
	s.cancel()
	_ = s.body.Close()
}

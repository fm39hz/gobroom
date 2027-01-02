package daemon

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/ranking"
)

func TestEventStreamAnnouncesChanges(t *testing.T) {
	d := newNetworkControlDaemon(t)
	stream, err := control.Events(t.Context(), d.config.IPCPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	events := make(chan control.Event)
	go func() {
		defer close(events)
		for {
			event, err := stream.Next()
			if err != nil {
				return
			}
			events <- event
		}
	}()
	// collect merges events until every wanted topic was named.
	collect := func(wanted ...control.Topic) []control.Topic {
		t.Helper()
		var seen []control.Topic
		deadline := time.After(5 * time.Second)
		for {
			if !slices.ContainsFunc(wanted, func(topic control.Topic) bool { return !slices.Contains(seen, topic) }) {
				return seen
			}
			select {
			case event, open := <-events:
				if !open {
					t.Fatalf("the stream closed after %v", seen)
				}
				seen = append(seen, event.Topics...)
			case <-deadline:
				t.Fatalf("saw %v, want %v", seen, wanted)
			}
		}
	}
	if first := <-events; len(first.Topics) != len(control.Topics) {
		t.Errorf("the first event names %v", first.Topics)
	}
	d.appendLog("info", "something happened")
	if seen := collect(control.TopicLogs); slices.Contains(seen, control.TopicPhysical) {
		t.Errorf("a log line announced %v", seen)
	}
	if _, err := control.Call(t.Context(), d.config.IPCPath, control.ProvidersCreate, control.CreateProviderInput{Name: "Demo", Prefix: "demo", BaseURL: "https://demo.test/v1"}); err != nil {
		t.Fatal(err)
	}
	collect(control.TopicProviders, control.TopicModels, control.TopicStandings)

	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = d.Stop(context.Background()) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("an open event stream keeps the daemon from stopping")
	}
	for range events { // ends with the stream
	}
}

func TestPublishingMergesAndNeverWaits(t *testing.T) {
	var hub eventHub
	hub.publish(control.TopicLogs) // nobody listens
	stream := hub.open()
	for range 10_000 { // nobody reads
		hub.publish(control.TopicHealth)
		hub.publish(control.TopicUsage, control.TopicHealth)
	}
	if got := stream.take().Topics; !slices.Equal(got, []control.Topic{control.TopicHealth, control.TopicUsage}) {
		t.Errorf("merged into %v", got)
	}
	if got := stream.take().Topics; len(got) != 0 {
		t.Errorf("reported twice: %v", got)
	}
	hub.close(stream)
	hub.publish(control.TopicLogs)
	if got := stream.take().Topics; len(got) != 0 {
		t.Errorf("a closed stream still collects %v", got)
	}
	if allocations := testing.AllocsPerRun(100, func() { hub.publish(control.TopicUsage) }); allocations != 0 {
		t.Errorf("publishing allocates %v times", allocations)
	}
}

func TestEveryConfigurationChangeIsAnnounced(t *testing.T) {
	for _, method := range control.Methods() {
		_, verb, _ := strings.Cut(method.Name, ".")
		switch verb {
		case "create", "update", "delete", "upsert", "split", "reconcile", "pin", "prune", "apply":
			if !strings.HasPrefix(method.Name, "network_") && len(announced[method.Name]) == 0 {
				t.Errorf("%s changes state without an event", method.Name)
			}
		}
	}
}

type countedSource struct {
	calls   atomic.Int64
	release chan struct{}
}

func (*countedSource) ID() string { return "counted" }

func (s *countedSource) Fetch(ctx context.Context, _ *http.Client) (ranking.Snapshot, error) {
	s.calls.Add(1)
	select {
	case <-s.release:
	case <-ctx.Done():
		return ranking.Snapshot{}, ctx.Err()
	}
	return ranking.Snapshot{Source: "counted", FetchedAt: time.Now()}, nil
}

func TestLeaderboardsRefreshInTheBackground(t *testing.T) {
	d := newNetworkControlDaemon(t)
	source := &countedSource{release: make(chan struct{}, 8)}
	d.rankingSources = []ranking.Source{source}

	if err := d.renewStandings(t.Context(), time.Now().Add(1000*time.Hour)); err != nil || source.calls.Load() != 0 {
		t.Fatalf("a daemon nobody asked made %d downloads, %v", source.calls.Load(), err)
	}

	// The caller leaves; the download goes on, and a second caller joins it.
	leaving, leave := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() {
		_, err := d.controlPhysicalModelsRefreshStandings(leaving, control.None{})
		first <- err
	}()
	for source.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	leave()
	if err := <-first; err == nil {
		t.Error("a caller that left got an answer")
	}
	source.release <- struct{}{}
	if _, err := d.controlPhysicalModelsRefreshStandings(t.Context(), control.None{}); err != nil {
		t.Fatal(err)
	}
	if calls := source.calls.Load(); calls > 2 {
		t.Errorf("%d downloads for two callers", calls)
	}

	before := source.calls.Load()
	if err := d.renewStandings(t.Context(), time.Now()); err != nil || source.calls.Load() != before {
		t.Errorf("fresh boards were downloaded again: %v", err)
	}
	source.release <- struct{}{}
	if err := d.renewStandings(t.Context(), time.Now().Add(25*time.Hour)); err != nil || source.calls.Load() != before+1 {
		t.Errorf("old boards were not renewed: %d downloads, %v", source.calls.Load()-before, err)
	}
	// The stored date is still a day old at that clock, as if a source were down.
	if err := d.renewStandings(t.Context(), time.Now().Add(25*time.Hour+backgroundCheck)); err != nil || source.calls.Load() != before+1 {
		t.Errorf("a source that stays down is asked at every check: %v", err)
	}
}

package opencodefree

import (
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestOpenCodeSessionIsolation(t *testing.T) {
	s := newSessions()
	route := provider.Route{NodeID: "node"}
	request := provider.NormalizedRequest{}
	request.Session.ID = "conversation-a"
	a, err := s.resolve(request, route, provider.Credential{ConnectionID: "account-a"})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`).MatchString(a) {
		t.Fatal("invalid session shape")
	}
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			got, err := s.resolve(request, route, provider.Credential{ConnectionID: "account-a"})
			if err != nil || got != a {
				t.Error("parallel request changed conversation session")
			}
		})
	}
	wg.Wait()
	b, err := s.resolve(request, route, provider.Credential{ConnectionID: "account-b"})
	if err != nil || b == a {
		t.Fatal("accounts shared session")
	}
	request.Session.ID = "conversation-b"
	c, err := s.resolve(request, route, provider.Credential{ConnectionID: "account-a"})
	if err != nil || c == a {
		t.Fatal("conversations shared session")
	}
}

func TestOpenCodeSessionCacheRemainsBoundedAfterClockRollback(t *testing.T) {
	s := newSessions()
	for i := range 1024 {
		var key [32]byte
		key[0], key[1] = byte(i+1), byte((i+1)>>8)
		s.entries[key] = sessionEntry{id: "old", used: time.Now().Add(time.Hour)}
	}
	request := provider.NormalizedRequest{}
	request.Session.ID = "new-conversation"
	if _, err := s.resolve(request, provider.Route{NodeID: "new"}, provider.Credential{}); err != nil {
		t.Fatal(err)
	}
	if len(s.entries) > 1024 {
		t.Fatalf("cache escaped bound after clock rollback: %d", len(s.entries))
	}
}

func TestOpenCodeAnonymousRequestsNeverShareSession(t *testing.T) {
	s := newSessions()
	a, err := s.resolve(provider.NormalizedRequest{}, provider.Route{NodeID: "node"}, provider.Credential{ConnectionID: "public"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.resolve(provider.NormalizedRequest{}, provider.Route{NodeID: "node"}, provider.Credential{ConnectionID: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("unrelated anonymous requests shared upstream session")
	}
	if len(s.entries) != 0 {
		t.Fatal("anonymous requests were retained as conversation affinity")
	}
}

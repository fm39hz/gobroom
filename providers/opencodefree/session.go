package opencodefree

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type sessionEntry struct {
	id   string
	used time.Time
}
type sessions struct {
	mu      sync.Mutex
	entries map[[32]byte]sessionEntry
}

func newSessions() *sessions { return &sessions{entries: make(map[[32]byte]sessionEntry)} }

// Session IDs follow the upstream v2 descending timestamp contract. Cache keys
// include the source and principal; raw credentials never become cache keys.
// Anonymous calls get independent sessions. Explicit conversation affinity is
// ephemeral: restart renews its upstream cache identity, never its transcript.
func (s *sessions) resolve(r provider.NormalizedRequest, route provider.Route, credential provider.Credential) (string, error) {
	conversation := r.Session.ID
	if conversation == "" {
		conversation = r.Session.Conversation
	}
	if conversation == "" {
		conversation, _ = r.Raw["prompt_cache_key"].(string)
	}
	if conversation == "" {
		conversation, _ = r.Raw["session_id"].(string)
	}
	if conversation == "" {
		return mintSession(time.Now()), nil
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s\x00%s", route.NodeID, route.ExternalModel, credential.ConnectionID, credential.Generation, r.Session.Client, conversation)))
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if entry, ok := s.entries[key]; ok && !entry.used.After(now) && now.Sub(entry.used) < 2*time.Hour {
		entry.used = now
		s.entries[key] = entry
		return entry.id, nil
	}
	if len(s.entries) >= 1024 {
		var oldestKey [32]byte
		var oldest time.Time
		for k, e := range s.entries {
			if oldest.IsZero() || e.used.Before(oldest) {
				oldestKey, oldest = k, e.used
			}
		}
		delete(s.entries, oldestKey)
	}
	id := mintSession(now)
	s.entries[key] = sessionEntry{id: id, used: now}
	return id, nil
}

func mintSession(now time.Time) string {
	stamp := (^(uint64(now.UnixMilli())*4096 + 1)) & ((1 << 48) - 1)
	return fmt.Sprintf("ses_%012x%s", stamp, rand.Text()[:14])
}

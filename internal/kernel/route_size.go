package kernel

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fm39hz/gobroom/internal/normalize"
)

// A refused size is remembered briefly: plans and limits change without notice.
const (
	refusedSizeTTL  = time.Hour
	maxRefusedSizes = 4096
)

// refusedSizes remembers which request sizes a route refused. Published limits
// describe the model; the real one also depends on the provider, plan and
// account, and is often not published at all.
type refusedSizes struct {
	mu    sync.Mutex
	items map[refusedSizeKey]refusedSize
}

type refusedSizeKey struct {
	route, connection string
	operation         normalize.Operation
	generation        RouteHealthGeneration
}

type refusedSize struct {
	input, output int64
	until         time.Time
}

func newRefusedSizeKey(route Route, operation normalize.Operation) refusedSizeKey {
	generation := route.HealthGeneration
	generation.Credential = "" // a token refresh changes no limit
	return refusedSizeKey{route: route.ID, connection: route.CredentialID, operation: operation, generation: generation}
}

func (s *refusedSizes) remember(route Route, requirements RequestRequirements, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := newRefusedSizeKey(route, requirements.Operation)
	if _, known := s.items[key]; !known && len(s.items) >= maxRefusedSizes {
		for other, size := range s.items {
			if !now.Before(size.until) {
				delete(s.items, other)
			}
		}
		if len(s.items) >= maxRefusedSizes {
			return
		}
	}
	if s.items == nil {
		s.items = map[refusedSizeKey]refusedSize{}
	}
	s.items[key] = refusedSize{input: requirements.EstimatedInputTokens, output: requirements.ReservedOutputTokens, until: now.Add(refusedSizeTTL)}
}

// refuses reports a request at least as large, in input and in reserved output,
// as one the route refused. Which of the two was too large is not known.
func (s *refusedSizes) refuses(route Route, requirements RequestRequirements, now time.Time) (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	size, known := s.items[newRefusedSizeKey(route, requirements.Operation)]
	if !known || !now.Before(size.until) || requirements.EstimatedInputTokens < size.input || requirements.ReservedOutputTokens < size.output {
		return false, ""
	}
	return true, fmt.Sprintf("about %d input tokens is too large: this route recently refused about %d", requirements.EstimatedInputTokens, size.input)
}

// mediaTokens stands in for one inline attachment. Providers price media by
// dimensions or pages, never by the length of its base64 text.
const mediaTokens = 1600

// inlineMedia counts base64 attachments in a request body and their bytes.
func inlineMedia(value any) (count, size int) {
	add := func(nested any) {
		nestedCount, nestedSize := inlineMedia(nested)
		count, size = count+nestedCount, size+nestedSize
	}
	switch value := value.(type) {
	case string:
		if head, _, found := strings.Cut(value[:min(len(value), 256)], ","); found && strings.HasPrefix(head, "data:") && strings.HasSuffix(head, ";base64") {
			return 1, len(value)
		}
	case []any:
		for _, item := range value {
			add(item)
		}
	case map[string]any:
		data, inline := value["data"].(string)
		if inline {
			inline = false
			for _, label := range []string{"media_type", "mime_type", "mimeType", "format"} {
				if _, labelled := value[label].(string); labelled {
					inline = true
				}
			}
		}
		for name, item := range value {
			if !inline || name != "data" {
				add(item)
			}
		}
		if inline {
			count, size = count+1, size+len(data)
		}
	}
	return count, size
}

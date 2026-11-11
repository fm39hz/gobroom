package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPhysicalSplitConcurrentWritersFenceSourceSnapshot(t *testing.T) {
	s, _ := splitFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first, err := s.PreviewPhysicalSplit(t.Context(), PhysicalSplitPreviewInput{Source: "source", TargetName: "first", RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.PreviewPhysicalSplit(t.Context(), PhysicalSplitPreviewInput{Source: "source", TargetName: "second", RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, draft := range []PhysicalSplitDraft{first, second} {
		go func(draft PhysicalSplitDraft) { <-start; _, err := s.SplitPhysicalModel(ctx, draft); results <- err }(draft)
	}
	close(start)
	successes, conflicts := 0, 0
	for range 2 {
		select {
		case err := <-results:
			if err == nil {
				successes++
			} else if errors.Is(err, ErrPhysicalSplitStale) {
				conflicts++
			} else {
				t.Fatalf("unexpected writer failure: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("split writers exceeded deadline")
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	models, err := s.PhysicalModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("concurrent split left partial destinations: %d", len(models))
	}
	source, err := s.PhysicalModel("source")
	if err != nil {
		t.Fatal(err)
	}
	if len(source.Sources) != 2 || source.Sources[0].RouteID != "route-b" || source.Sources[1].RouteID != "route-c" {
		t.Fatal("remaining source order changed")
	}
}

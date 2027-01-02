package daemon

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/ranking"
)

type rankingStub struct {
	id    string
	value float64
	err   error
}

func (s *rankingStub) ID() string { return s.id }
func (s *rankingStub) Fetch(context.Context, *http.Client) (ranking.Snapshot, error) {
	return ranking.Snapshot{Source: s.id, FetchedAt: time.Now(), Boards: []ranking.Scores{{Board: "arena-webdev", Models: map[string]ranking.Score{"glm-5-3": {Name: "GLM-5.3", Value: s.value}}}}}, s.err
}

func TestStandingsKeepEarlierDataAndNeverTouchRouting(t *testing.T) {
	d := newNetworkControlDaemon(t)
	stub := &rankingStub{id: "arena", value: 1500}
	broken := &rankingStub{id: "openrouter", err: errors.New("offline")}
	d.rankingSources = []ranking.Source{stub, broken}
	for _, name := range []string{"aion-3.5", "glm-5.3"} {
		if err := d.store.UpsertPhysicalModel(control.PhysicalModel{Name: name, Policy: control.StrategySpec{Ref: control.StrategyRef("ordered-fallback", 1)}, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	version := d.server.Control().Snapshot().Version
	standing := func(name string) control.ModelStanding {
		t.Helper()
		view, err := d.controlPhysicalModelsStandings(t.Context(), control.None{})
		if err != nil {
			t.Fatal(err)
		}
		for _, model := range view.Models {
			if model.Name == name {
				return model
			}
		}
		t.Fatalf("%s has no standing", name)
		return control.ModelStanding{}
	}

	refresh, err := d.controlPhysicalModelsRefreshStandings(t.Context(), control.None{})
	if err != nil || refresh.Sources[0].Boards != 1 || refresh.Sources[1].Error != "offline" {
		t.Fatalf("refresh = %+v, %v; one failing source must not stop the other", refresh, err)
	}
	if code := standing("glm-5.3").Needs["code"]; code.Score() != 100 || code.Position != 1 {
		t.Errorf("glm-5.3 stands at %+v", code)
	}
	if _, err := d.controlPhysicalModelsPin(t.Context(), control.PinParams{ID: "aion-3.5", Pinned: true}); err != nil {
		t.Fatal(err)
	}
	if model := standing("aion-3.5"); !model.Pinned || model.Needs["code"].Position != 1 {
		t.Errorf("a pinned model stands at %+v", model)
	}
	if _, err := d.controlPhysicalModelsPin(t.Context(), control.PinParams{ID: "missing", Pinned: true}); control.CodeOf(err) != control.CodeNotFound {
		t.Errorf("pinning an unknown model gave %v", err)
	}

	stub.err = errors.New("offline")
	if _, err := d.controlPhysicalModelsRefreshStandings(t.Context(), control.None{}); control.CodeOf(err) != control.CodeUnavailable {
		t.Errorf("refresh without any source gave %v", err)
	}
	if standing("glm-5.3").Needs["code"].Score() != 100 {
		t.Error("a failed refresh dropped the earlier ranking")
	}
	if now := d.server.Control().Snapshot().Version; now != version {
		t.Errorf("ranking published a routing snapshot: %v -> %v", version, now)
	}
}

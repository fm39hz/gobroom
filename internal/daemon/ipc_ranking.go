package daemon

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/ranking"
)

const rankingRefreshTimeout = 45 * time.Second

func (d *Daemon) controlPhysicalModelsStandings(context.Context, control.None) (control.ModelStandings, error) {
	items, err := d.store.PhysicalModels()
	if err != nil {
		return control.ModelStandings{}, err
	}
	pins, err := d.store.PinnedModels()
	if err != nil {
		return control.ModelStandings{}, err
	}
	snapshots, err := d.store.RankingSnapshots()
	if err != nil {
		return control.ModelStandings{}, err
	}
	models := make([]ranking.Model, 0, len(items))
	for _, item := range items {
		models = append(models, ranking.Model{ID: item.ID, Name: item.Name, Canonical: item.Identity.CanonicalName})
	}
	return ranking.Rank(models, pins, snapshots), nil
}

func (d *Daemon) controlPhysicalModelsPin(_ context.Context, input control.PinParams) (control.PinParams, error) {
	if input.ID == "" {
		return control.PinParams{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	id, err := d.store.PinModel(input.ID, input.Pinned)
	return control.PinParams{ID: id, Pinned: input.Pinned}, err
}

// controlPhysicalModelsRefreshStandings is the only code that contacts ranking
// sites, and only a person's request reaches it. A source that fails keeps its
// previous data.
func (d *Daemon) controlPhysicalModelsRefreshStandings(ctx context.Context, _ control.None) (control.StandingsRefresh, error) {
	ctx, cancel := context.WithTimeout(ctx, rankingRefreshTimeout)
	defer cancel()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	sources := d.rankingSources
	if sources == nil {
		sources = ranking.Sources()
	}
	result := control.StandingsRefresh{Sources: make([]control.StandingsSource, len(sources))}
	var group sync.WaitGroup
	for index, source := range sources {
		group.Go(func() {
			report := control.StandingsSource{ID: source.ID()}
			snapshot, err := source.Fetch(ctx, client)
			if err == nil {
				report.Boards = len(snapshot.Boards)
				err = d.store.SaveRankingSnapshot(snapshot)
			}
			if err != nil {
				report.Error = err.Error()
			}
			result.Sources[index] = report
		})
	}
	group.Wait()
	var failures []string
	for _, report := range result.Sources {
		if report.Error != "" {
			failures = append(failures, report.ID+": "+report.Error)
		}
	}
	if len(failures) == len(sources) {
		return control.StandingsRefresh{}, control.Fail(control.CodeUnavailable, "no ranking source answered; earlier rankings are kept: "+strings.Join(failures, "; "))
	}
	return result, nil
}

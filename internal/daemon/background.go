package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/ranking"
)

const (
	backgroundCheck    = 15 * time.Minute
	leaderboardsMaxAge = 24 * time.Hour
	accountsMaxAge     = time.Hour
	// A source that stays down must not cause a download at every check.
	leaderboardsRetry = 6 * time.Hour
)

// standingsRun is one download of leaderboards and account balances. It belongs
// to the daemon: callers wait for it, and it goes on when they leave.
type standingsRun struct {
	done   chan struct{}
	result control.StandingsRefresh
	err    error
}

// refreshStandings starts a download, or returns the one already running.
func (d *Daemon) refreshStandings() *standingsRun {
	d.standingsMu.Lock()
	defer d.standingsMu.Unlock()
	if d.standingsRun != nil {
		return d.standingsRun
	}
	run := &standingsRun{done: make(chan struct{})}
	d.standingsRun = run
	d.background.Go(func() {
		run.result, run.err = d.downloadStandings(d.runCtx)
		d.standingsMu.Lock()
		d.standingsRun = nil
		d.standingsMu.Unlock()
		close(run.done)
		d.events.publish(control.TopicStandings)
	})
	return run
}

// runBackgroundRefresh keeps leaderboards and balances fresh. It renews only
// what a person has downloaded before, so a daemon nobody asked contacts no
// ranking site.
func (d *Daemon) runBackgroundRefresh(ctx context.Context) {
	ticker := time.NewTicker(backgroundCheck)
	defer ticker.Stop()
	for {
		if err := d.renewStandings(ctx, time.Now()); err != nil && ctx.Err() == nil {
			d.appendLog("warn", fmt.Sprintf("background refresh failed, earlier data stays: %v", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// claimLeaderboards reports whether the background may download them now.
func (d *Daemon) claimLeaderboards(now time.Time) bool {
	d.standingsMu.Lock()
	defer d.standingsMu.Unlock()
	if now.Sub(d.standingsTried) < leaderboardsRetry {
		return false
	}
	d.standingsTried = now
	return true
}

func (d *Daemon) renewStandings(ctx context.Context, now time.Time) error {
	snapshots, err := d.store.RankingSnapshots()
	if err != nil {
		return err
	}
	for _, snapshot := range snapshots {
		if snapshot.Format < ranking.SnapshotFormat || now.Sub(snapshot.FetchedAt) > leaderboardsMaxAge {
			if !d.claimLeaderboards(now) {
				break
			}
			run := d.refreshStandings()
			<-run.done // ends with the daemon's context
			return run.err
		}
	}
	reports, err := d.store.AccountReports()
	if err != nil {
		return err
	}
	for _, report := range reports {
		if now.Sub(report.FetchedAt) > accountsMaxAge {
			ctx, cancel := context.WithTimeout(ctx, rankingRefreshTimeout)
			defer cancel()
			_, err := d.refreshAccounts(ctx)
			d.events.publish(control.TopicStandings)
			return err
		}
	}
	return nil
}

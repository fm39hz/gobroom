package daemon

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/store"
)

// modelAccess says for every Physical model what its usable routes cost. It
// starts from the published routes, so a disabled account or a model an account
// does not list counts for nothing.
func (d *Daemon) modelAccess(models []store.PhysicalModel) (map[string]access.Summary, error) {
	connections, err := d.store.Connections("")
	if err != nil {
		return nil, err
	}
	nodes, err := d.store.ProviderNodes()
	if err != nil {
		return nil, err
	}
	reports, err := d.store.AccountReports()
	if err != nil {
		return nil, err
	}
	prices, err := d.store.RoutePrices()
	if err != nil {
		return nil, err
	}
	definitions := make(map[string]string, len(nodes))
	for _, node := range nodes {
		definitions[node.ID] = node.DefinitionID
	}
	accounts := make(map[string]access.Account, len(connections))
	for _, connection := range connections {
		account := access.Account{Billing: connection.Billing, CredentialType: connection.CredentialType, DefinitionID: definitions[connection.ProviderNodeID]}
		if report, ok := reports[connection.ID]; ok {
			account.Report = &report
		}
		accounts[connection.ID] = account
	}

	waiting := d.waitingQuotas(time.Now())
	offers := map[string][]access.Offer{}
	for _, route := range d.server.Control().Snapshot().Routes {
		if !route.Enabled {
			continue
		}
		id, _, _ := strings.Cut(route.ID, "@")
		offer := access.Classify(prices[id], accounts[route.CredentialID])
		offer.RouteID, offer.ConnectionID = id, route.CredentialID
		for _, model := range []string{"", route.ExternalModel} {
			if until, ok := waiting[quotaOwner{route.CredentialID, model}]; ok {
				offer.Waiting = true
				if !until.IsZero() && (offer.Until == nil || until.After(*offer.Until)) {
					offer.Until = &until
				}
			}
		}
		offers[id] = append(offers[id], offer)
	}
	result := make(map[string]access.Summary, len(models))
	for _, model := range models {
		var all []access.Offer
		for _, source := range model.Sources {
			all = append(all, offers[source.RouteID]...)
		}
		result[model.ID] = access.Summarize(all)
	}
	return result, nil
}

type quotaOwner struct{ connection, model string }

// waitingQuotas lists what is out of quota now and when it can be tried again.
func (d *Daemon) waitingQuotas(now time.Time) map[quotaOwner]time.Time {
	result := map[quotaOwner]time.Time{}
	if d.policy == nil {
		return result
	}
	for _, snapshot := range d.policy.Quotas() {
		if !snapshot.Exhausted(now) {
			continue
		}
		var until time.Time
		if snapshot.ResetAt != nil {
			until = *snapshot.ResetAt
		} else if snapshot.LocalRetryAt != nil {
			until = *snapshot.LocalRetryAt
		}
		owner := quotaOwner{snapshot.ConnectionID, snapshot.ModelRef}
		if until.After(result[owner]) {
			result[owner] = until
		}
	}
	return result
}

// refreshAccounts asks providers that can tell how their accounts pay. Each
// account's key goes only to the provider it belongs to.
func (d *Daemon) refreshAccounts(ctx context.Context) ([]control.AccountRefresh, error) {
	readers := d.accountReaders
	if readers == nil {
		readers = access.Readers()
	}
	nodes, err := d.store.ProviderNodes()
	if err != nil {
		return nil, err
	}
	service := d.discoveryService(nil)
	result := []control.AccountRefresh{}
	var group sync.WaitGroup
	var lock sync.Mutex
	for _, node := range nodes {
		if !node.Enabled {
			continue
		}
		for _, reader := range readers {
			if !reader.Matches(node.BaseURL) {
				continue
			}
			connections, err := d.store.Connections(node.ID)
			if err != nil {
				return nil, err
			}
			for _, connection := range connections {
				if !connection.Enabled {
					continue
				}
				group.Go(func() {
					item := control.AccountRefresh{ConnectionID: connection.ID, Name: node.Name + " / " + connection.Name}
					report, principal, err := service.ReadAccount(ctx, node.ID, connection.ID, reader)
					if err == nil {
						err = d.store.SaveAccountReport(connection.ID, principal, report)
					}
					if err != nil {
						item.Error = err.Error()
					} else {
						item.Report = &report
					}
					lock.Lock()
					defer lock.Unlock()
					result = append(result, item)
				})
			}
			break
		}
	}
	group.Wait()
	return result, nil
}

package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/quota"
	"github.com/fm39hz/gobroom/internal/ranking"
	"github.com/fm39hz/gobroom/internal/store"
)

// routerFixture answers like OpenRouter from a local address.
type routerFixture struct {
	access.OpenRouter
	url string
}

func (r routerFixture) Matches(baseURL string) bool { return baseURL == r.url }

func TestModelsNoAccountCanUseAreHidden(t *testing.T) {
	credit := "0"
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer router-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[
				{"id":"acme/paid-only","pricing":{"prompt":"0.000001","completion":"0.000004"}},
				{"id":"acme/shared","pricing":{"prompt":"0.000002","completion":"0.000004"}},
				{"id":"acme/gift:free","pricing":{"prompt":"0","completion":"0"}}]}`))
		case "/v1/key":
			_, _ = w.Write([]byte(`{"data":{"is_free_tier":false,"limit_remaining":null}}`))
		case "/v1/credits":
			_, _ = w.Write([]byte(`{"data":{"total_credits":` + credit + `,"total_usage":0}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer router.Close()
	club := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"acme/shared"}]}`))
	}))
	defer club.Close()

	d := newNetworkControlDaemon(t)
	d.accountReaders = []access.Reader{routerFixture{url: router.URL + "/v1"}}
	d.rankingSources = []ranking.Source{&rankingStub{id: "arena", value: 1500}}
	connect := func(prefix, url, secret, billing string) store.ConnectionRecord {
		t.Helper()
		created := networkControlCall(t, d, "providers.create", map[string]any{"name": prefix, "prefix": prefix, "baseUrl": url + "/v1"})
		if !created.OK {
			t.Fatal(created.Error)
		}
		node := created.Result.(store.ProviderNode)
		response := networkControlCall(t, d, "connections.create", map[string]any{"providerNodeId": node.ID, "name": "main", "secret": secret, "billing": billing})
		if !response.OK {
			t.Fatal(response.Error)
		}
		account := response.Result.(store.ConnectionRecord)
		if response := networkControlCall(t, d, "providers.refresh_models", map[string]any{"nodeId": node.ID, "connectionId": account.ID, "reconcile": true}); !response.OK {
			t.Fatal(response.Error)
		}
		return account
	}
	routerAccount := connect("router", router.URL, "router-key", "")
	standing := func(name string) control.ModelStanding {
		t.Helper()
		view, err := d.controlPhysicalModelsStandings(t.Context(), control.None{})
		if err != nil {
			t.Fatal(err)
		}
		for _, model := range view.Models {
			if strings.HasPrefix(model.Name, name) {
				return model
			}
		}
		t.Fatalf("%s has no standing", name)
		return control.ModelStanding{}
	}
	check := func(when, name string, class access.Class, hidden bool) {
		t.Helper()
		if got := standing(name); got.Access.Class != class || got.Hidden != hidden {
			t.Errorf("%s: %s is %q hidden=%v, want %q hidden=%v", when, name, got.Access.Class, got.Hidden, class, hidden)
		}
	}

	check("before the balance is read", "paid-only", access.Metered, false)
	version := d.server.Control().Snapshot().Version
	refresh, err := d.controlPhysicalModelsRefreshStandings(t.Context(), control.None{})
	if err != nil || len(refresh.Accounts) != 1 || refresh.Accounts[0].Error != "" {
		t.Fatalf("refresh = %+v, %v", refresh, err)
	}
	if now := d.server.Control().Snapshot().Version; now != version {
		t.Error("reading a balance published a routing snapshot")
	}
	check("no credit", "paid-only", access.Locked, true)
	check("no credit", "shared", access.Locked, true)
	check("no credit", "gift", access.Free, false)

	clubAccount := connect("club", club.URL, "club-key", "plan")
	check("another account has it", "shared", access.Plan, false)

	until := time.Now().Add(time.Hour)
	zero := 0.0
	spent := quota.Snapshot{ProviderNodeID: clubAccount.ProviderNodeID, ConnectionID: clubAccount.ID, ModelRef: "acme/shared", WindowName: "day", Remaining: &zero, ResetAt: &until, ObservedAt: time.Now(), Source: "error_body"}
	if _, err := d.controlQuotaSet(t.Context(), spent); err != nil {
		t.Fatal(err)
	}
	if got := standing("shared"); got.Access.Class != access.Plan || !got.Access.Waiting || got.Access.Until == nil || got.Hidden {
		t.Errorf("out of quota for now: %+v", got)
	}

	if _, err := d.controlPhysicalModelsPin(t.Context(), control.PinParams{ID: standing("paid-only").ID, Pinned: true}); err != nil {
		t.Fatal(err)
	}
	check("pinned", "paid-only", access.Locked, false)
	if _, err := d.controlPhysicalModelsPin(t.Context(), control.PinParams{ID: standing("paid-only").ID}); err != nil {
		t.Fatal(err)
	}

	credit = "20"
	if _, err := d.controlPhysicalModelsRefreshStandings(t.Context(), control.None{}); err != nil {
		t.Fatal(err)
	}
	check("credit bought", "paid-only", access.Metered, false)
	if response := networkControlCall(t, d, "connections.update", map[string]any{"id": routerAccount.ID, "billing": "free_models"}); !response.OK {
		t.Fatal(response.Error)
	}
	check("the owner wants free models only", "paid-only", access.Locked, true)
}

package netpolicy

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
)

type nonreflexiveTransport struct {
	value  float64
	builds *atomic.Int32
}

func (n nonreflexiveTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return managerTestResponse(r), nil
}

func (n nonreflexiveTransport) RebindProxy(func(*http.Request) (*url.URL, error)) (ManagedRoundTripper, error) {
	n.builds.Add(1)
	return &managerTestOwned{}, nil
}

func TestManagerRejectsNonreflexiveCacheKeysBeforeBuildingPools(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	if err := manager.Replace(map[string]Assignment{
		"override": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true},
		"inherit":  {Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	var builds atomic.Int32
	base := &http.Client{Transport: nonreflexiveTransport{value: math.NaN(), builds: &builds}}
	ctx := managerTestContext(t, manager, "override")
	for range 100 {
		if _, err := HTTPClient(ctx, base); !errors.Is(err, ErrUnsupportedTransport) {
			t.Fatalf("non-reflexive cache key accepted: %v", err)
		}
	}
	if builds.Load() != 0 {
		t.Fatal("rejected cache keys allocated pools")
	}
	ctx = managerTestContext(t, manager, "inherit")
	if got := managerTestGet(t, managerTestClient(t, ctx, base), ctx, "http://fixture.invalid"); got != "witness" {
		t.Fatal("inherit unnecessarily rejected a transport that needs no cache")
	}
}

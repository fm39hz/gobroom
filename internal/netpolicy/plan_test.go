package netpolicy

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestManagerGenericPlanUsesOneOwnedPool(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	var builds atomic.Int32
	owned := &managerTestOwned{}
	plan := Plan{Build: func(http.RoundTripper) (ManagedRoundTripper, error) {
		builds.Add(1)
		return owned, nil
	}}
	if err := manager.Replace(map[string]Assignment{"connection": {Key: "module-plan-v1", Plan: plan, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, manager, "connection")
	base := &http.Client{Transport: &http.Transport{}}
	for range 100 {
		if got := managerTestGet(t, managerTestClient(t, ctx, base), ctx, "http://fixture.invalid"); got != "witness" {
			t.Fatal(got)
		}
	}
	if builds.Load() != 1 {
		t.Fatalf("module plan built %d pools", builds.Load())
	}
	manager.Close()
	if owned.closes.Load() != 1 {
		t.Fatal("module-owned pool not cleaned up")
	}
}

func TestManagerRejectsInvalidPlanWithoutReplacingCurrent(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	valid := Assignment{Key: "borrow", Plan: Plan{BorrowBase: true}, Enabled: true}
	if err := manager.Replace(map[string]Assignment{"connection": valid}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, manager, "connection")
	for _, bad := range []Assignment{
		{Key: "empty-plan", Enabled: true},
		{Plan: Plan{BorrowBase: true}, Enabled: true},
		{Key: "two-owners", Plan: Plan{BorrowBase: true, Build: func(http.RoundTripper) (ManagedRoundTripper, error) { return &managerTestOwned{}, nil }}, Enabled: true},
	} {
		if err := manager.Replace(map[string]Assignment{"connection": bad}); err == nil {
			t.Fatal("invalid plan accepted")
		}
		if err := ValidateContext(ctx); err != nil {
			t.Fatalf("invalid update revoked working context: %v", err)
		}
	}
}

func TestCapturedNetworkHandleHasIndependentParentAndCannotRevive(t *testing.T) {
	manager := NewManager()
	defer manager.Close()
	if err := manager.Replace(map[string]Assignment{"connection": {Key: "first", Plan: Plan{BorrowBase: true}, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	parent, cancel := context.WithCancel(t.Context())
	ctx, err := manager.Context(parent, "connection")
	if err != nil {
		t.Fatal(err)
	}
	handle := Capture(ctx)
	cancel()
	resumed, err := handle.Context(t.Context())
	if err != nil || ValidateContext(resumed) != nil {
		t.Fatalf("frontend cancellation ended daemon-owned handle: %v", err)
	}
	if err := manager.Replace(map[string]Assignment{"connection": {Key: "second", Plan: Plan{BorrowBase: true}, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Context(t.Context()); err == nil {
		t.Fatal("retired handle was revived")
	}
	if _, err := manager.Context(ctx, "connection"); err == nil {
		t.Fatal("stale parent context rebound to new authority")
	}
}

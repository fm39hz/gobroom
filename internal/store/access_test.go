package store

import (
	"context"
	"testing"

	"github.com/fm39hz/gobroom/internal/access"
)

func TestBillingAndAccountReports(t *testing.T) {
	s, err := Open(t.TempDir() + "/access.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	node, err := s.CreateProviderNode(CreateProviderNodeInput{Name: "Demo", Prefix: "demo", BaseURL: "https://demo.test/v1", Protocol: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateConnection(CreateConnectionInput{ProviderNodeID: node.ID, Name: "bad", CredentialType: "api_key", Billing: "cheap"}); err == nil {
		t.Error("an unknown billing was accepted")
	}
	account, err := s.CreateConnection(CreateConnectionInput{ProviderNodeID: node.ID, Name: "main", CredentialType: "api_key", Secret: "one", Billing: "plan"})
	if err != nil || account.Billing != access.BillingPlan {
		t.Fatalf("create: %+v, %v", account, err)
	}
	binding, err := s.ConnectionCredentialBinding(context.Background(), account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAccountReport(account.ID, binding.PrincipalGeneration, access.Report{Source: "demo", NeverPaid: true}); err != nil {
		t.Fatal(err)
	}
	update := func(input UpdateConnectionInput) ConnectionRecord {
		t.Helper()
		input.ID = account.ID
		if _, err := s.UpdateConnection(input); err != nil {
			t.Fatal(err)
		}
		records, err := s.Connections(node.ID)
		if err != nil {
			t.Fatal(err)
		}
		return records[0]
	}
	reported := func() bool {
		t.Helper()
		reports, err := s.AccountReports()
		if err != nil {
			t.Fatal(err)
		}
		return reports[account.ID].NeverPaid
	}
	if got := update(UpdateConnectionInput{Name: "renamed"}); got.Billing != access.BillingPlan || !reported() {
		t.Errorf("a rename lost the billing %q or the report", got.Billing)
	}
	if got := update(UpdateConnectionInput{Billing: "auto"}); got.Billing != access.BillingAuto || !reported() {
		t.Errorf("auto left %q", got.Billing)
	}
	if update(UpdateConnectionInput{Secret: "two"}); reported() {
		t.Error("the report of a replaced key was kept")
	}
}

func TestRoutePricesComeFromTheProvidersModelList(t *testing.T) {
	s, err := Open(t.TempDir() + "/prices.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	node, err := s.CreateProviderNode(CreateProviderNodeInput{Name: "Demo", Prefix: "demo", BaseURL: "https://demo.test/v1", Protocol: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	for id, raw := range map[string]map[string]any{
		"route_priced": {"pricing": map[string]any{"prompt": "0.000001", "completion": "0.000002"}},
		"route_odd":    {"pricing": "ask sales"},
		"route_none":   nil,
	} {
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: id, ProviderNodeID: node.ID, Kind: "discovered", ExternalID: id, DisplayName: id, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	prices, err := s.RoutePrices()
	if err != nil || len(prices) != 1 || *prices["route_priced"] != (access.Price{Input: 1, Output: 2}) {
		t.Errorf("prices = %v, %v", prices, err)
	}
}

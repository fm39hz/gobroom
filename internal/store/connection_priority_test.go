package store

import "testing"

func TestConnectionPriorityDistinguishesZeroFromUnset(t *testing.T) {
	s, err := Open(t.TempDir() + "/priority.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	node, err := s.CreateProviderNode(CreateProviderNodeInput{Name: "Demo", Prefix: "demo", BaseURL: "https://demo.test/v1", Protocol: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	create := func(priority *int) (ConnectionRecord, error) {
		return s.CreateConnection(CreateConnectionInput{ProviderNodeID: node.ID, Name: "main", CredentialType: "api_key", Priority: priority})
	}
	unset, err := create(nil)
	if err != nil || unset.Priority != 100 {
		t.Fatalf("unset priority = %d, %v; want 100", unset.Priority, err)
	}
	if first, err := create(new(0)); err != nil || first.Priority != 0 {
		t.Fatalf("explicit 0 = %d, %v", first.Priority, err)
	}
	if _, err := create(new(-1)); err == nil {
		t.Error("a negative priority was accepted")
	}
	if kept, err := s.UpdateConnection(UpdateConnectionInput{ID: unset.ID, Name: "renamed"}); err != nil || kept.Priority != 100 {
		t.Errorf("rename changed priority to %d, %v", kept.Priority, err)
	}
	if zeroed, err := s.UpdateConnection(UpdateConnectionInput{ID: unset.ID, Priority: new(0)}); err != nil || zeroed.Priority != 0 {
		t.Errorf("update to 0 = %d, %v", zeroed.Priority, err)
	}
	if _, err := s.UpdateConnection(UpdateConnectionInput{ID: unset.ID, Priority: new(-1)}); err == nil {
		t.Error("an update to a negative priority was accepted")
	}
}

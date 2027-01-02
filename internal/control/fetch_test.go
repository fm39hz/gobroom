package control

import (
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

func TestEmptyResultsStayValidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ipc.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	body := make(chan string, 2)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(<-body))
	})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	for answer, want := range map[string]string{
		`{"id":"","ok":true,"result":null}`: "null",
		`{"id":"","ok":true}`:               "null",
		`{"id":"","ok":true,"result":[]}`:   "[]",
	} {
		body <- answer
		body <- answer
		raw, err := Fetch(t.Context(), path, Request{Method: PhysicalModelsList.Name()})
		if err != nil || string(raw) != want {
			t.Errorf("%s is fetched as %q, %v", answer, string(raw), err)
		}
		if items, err := Call(t.Context(), path, PhysicalModelsList, None{}); err != nil || len(items) != 0 {
			t.Errorf("%s is read as %v, %v", answer, items, err)
		}
	}
}

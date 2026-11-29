package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

func TestReplayOrderAndSignatures(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if sig := r.Header.Get("X-Hub-Signature-256"); sig != "" {
			m := hmac.New(sha256.New, []byte(fixtures.GitHubSecret))
			m.Write(body)
			if sig != "sha256="+hex.EncodeToString(m.Sum(nil)) {
				t.Errorf("%s: signature does not match bytes on the wire", r.Header.Get("X-Fixture-Event-Id"))
			}
		}
		mu.Lock()
		got = append(got, r.Header.Get("X-Fixture-Event-Id"))
		mu.Unlock()
	}))
	defer srv.Close()

	for _, name := range []string{"github-pr-to-deploy", "arr-out-of-order-dup", "network-arr-grab"} {
		got = nil
		sc, err := fixtures.Load(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), sc, Options{Target: srv.URL, Speed: 0, RawPath: "/raw", FixtureHeaders: true}); err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, e := range sc.Events {
			if e.Kind != fixtures.KindControl {
				want = append(want, e.ID)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("%s: got %d deliveries, want %d", name, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: delivery %d = %s, want %s", name, i, got[i], want[i])
			}
		}
	}
}

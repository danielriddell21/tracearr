package proto

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/def"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

// Both engines must produce byte-identical Events from the same fixtures.
func TestEnginesAgree(t *testing.T) {
	sets := map[string]*def.Set{}
	for _, ec := range engines() {
		sets[ec.name] = loadPack(t, ec)
	}
	n := 0
	for _, sn := range scenarios {
		sc, _ := fixtures.Load(sn.name)
		for _, fe := range sc.Events {
			if fe.Kind == fixtures.KindControl {
				continue
			}
			var out []string
			for _, name := range []string{"cel", "expr"} {
				evs, err := sets[name].Handle(delivery(fe))
				if err != nil {
					t.Fatalf("%s/%s %s: %v", sn.name, fe.ID, name, err)
				}
				b, _ := json.Marshal(evs)
				out = append(out, string(b))
			}
			n++
			if out[0] != out[1] {
				t.Errorf("%s/%s differ:\n cel  %.400s\n expr %.400s", sn.name, fe.ID, out[0], out[1])
			}
		}
	}
	t.Logf("%d deliveries identical across engines", n)
}

const authSrc = `apiVersion: tracearr.dev/v1alpha1
kind: Source
metadata: { name: t }
spec:
  ingress: { kind: webhook, path: /webhook/t }
  auth: %s
  events:
    - { match: "true", type: t.ok }
`

func mac(h func() hash.Hash, key []byte, parts ...string) []byte {
	m := hmac.New(h, key)
	for _, p := range parts {
		m.Write([]byte(p))
	}
	return m.Sum(nil)
}

func TestAuthPresets(t *testing.T) {
	body := `{"a":1}`
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	whsec := base64.StdEncoding.EncodeToString([]byte("k3y-bytes"))
	sec := map[string]string{"S": "s3cret", "T": "tok", "W": "whsec_" + whsec, "U": "u", "P": "p"}
	get := func(n string) string { return sec[n] }
	cases := []struct {
		name, auth string
		hdr        map[string]string
		body       string
		ok         bool
	}{
		{"hmac sha256 hex prefix", `{ preset: hmac, header: X-Sig, prefix: "sha256=", secret_env: S }`, map[string]string{"X-Sig": "sha256=" + hex.EncodeToString(mac(sha256.New, []byte("s3cret"), body))}, body, true},
		{"hmac sha1 hex (X-Hub-Signature)", `{ preset: hmac, header: X-Hub-Signature, prefix: "sha1=", algorithm: sha1, secret_env: S }`, map[string]string{"X-Hub-Signature": "sha1=" + hex.EncodeToString(mac(sha1.New, []byte("s3cret"), body))}, body, true},
		{"hmac base64 no prefix", `{ preset: hmac, header: X-Sig, encoding: base64, secret_env: S }`, map[string]string{"X-Sig": base64.StdEncoding.EncodeToString(mac(sha256.New, []byte("s3cret"), body))}, body, true},
		{"hmac signed_content ts.body (stripe-like)", `{ preset: hmac, header: X-Sig, signed_content: "{ts}.{body}", timestamp_header: X-Ts, tolerance: 5m, secret_env: S }`, map[string]string{"X-Ts": ts, "X-Sig": hex.EncodeToString(mac(sha256.New, []byte("s3cret"), ts+"."+body))}, body, true},
		{"hmac tampered body", `{ preset: hmac, header: X-Sig, prefix: "sha256=", secret_env: S }`, map[string]string{"X-Sig": "sha256=" + hex.EncodeToString(mac(sha256.New, []byte("s3cret"), body))}, `{"a":2}`, false},
		{"hmac missing header", `{ preset: hmac, header: X-Sig, secret_env: S }`, nil, body, false},
		{"hmac stale timestamp", `{ preset: hmac, header: X-Sig, signed_content: "{ts}.{body}", timestamp_header: X-Ts, tolerance: 1m, secret_env: S }`, map[string]string{"X-Ts": strconv.FormatInt(now.Unix()-3600, 10), "X-Sig": hex.EncodeToString(mac(sha256.New, []byte("s3cret"), strconv.FormatInt(now.Unix()-3600, 10)+"."+body))}, body, false},
		{"standard-webhooks", `{ preset: standard-webhooks, secret_env: W }`, map[string]string{"webhook-id": "msg_1", "webhook-timestamp": ts, "webhook-signature": "v1," + base64.StdEncoding.EncodeToString(mac(sha256.New, []byte("k3y-bytes"), "msg_1."+ts+"."+body))}, body, true},
		{"bearer default", `{ preset: bearer, secret_env: T }`, map[string]string{"Authorization": "Bearer tok"}, body, true},
		{"bearer custom header, no prefix", `{ preset: bearer, header: X-Api-Key, prefix: "", secret_env: T }`, map[string]string{"X-Api-Key": "tok"}, body, true},
		{"bearer wrong", `{ preset: bearer, secret_env: T }`, map[string]string{"Authorization": "Bearer nope"}, body, false},
		{"basic ok", `{ preset: basic, username_env: U, password_env: P }`, map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))}, body, true},
		{"basic wrong pass", `{ preset: basic, username_env: U, password_env: P }`, map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("u:x"))}, body, false},
		{"secret unset => reject (default)", `{ preset: bearer, secret_env: NOPE }`, map[string]string{"Authorization": "Bearer "}, body, false},
		{"secret unset + when_secret_empty: skip", `{ preset: bearer, secret_env: NOPE, when_secret_empty: skip }`, nil, body, true},
	}
	for _, ec := range engines() {
		for _, c := range cases {
			t.Run(ec.name+"/"+c.name, func(t *testing.T) {
				src, _, errs := def.LoadBytes("t.yaml", []byte(fmt.Sprintf(authSrc, c.auth)), ec.eng, get)
				if len(errs) > 0 {
					t.Fatal(errs)
				}
				_, err := src.Handle(def.Delivery{Kind: "webhook", Path: "/webhook/t", Headers: c.hdr, Body: []byte(c.body), At: now})
				if c.ok && err != nil {
					t.Errorf("want accept, got %v", err)
				}
				if !c.ok && !errors.Is(err, def.ErrUnauthorized) {
					t.Errorf("want unauthorized, got %v", err)
				}
			})
		}
	}
	// fixtures: every fixture event is also rejected when its credential is damaged
	set := loadPack(t, engines()[0])
	sc, _ := fixtures.Load("github-pr-to-deploy")
	d := delivery(sc.Event("pr-opened"))
	d.Body = append([]byte(nil), d.Body...)
	d.Body[10] ^= 1
	if _, err := set.Handle(d); !errors.Is(err, def.ErrUnauthorized) {
		t.Errorf("tampered github body accepted: %v", err)
	}
	sc, _ = fixtures.Load("arr-movie-happy")
	d = delivery(sc.Event("grab"))
	d.Headers = map[string]string{}
	if _, err := set.Handle(d); !errors.Is(err, def.ErrUnauthorized) {
		t.Errorf("radarr without Authorization accepted: %v", err)
	}
}

// Broken configs: print the messages (go test -v -run TestBrokenConfigs) and assert each is rejected with file:line:col.
func TestBrokenConfigs(t *testing.T) {
	files, _ := filepath.Glob("testdata/broken/*.yaml")
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		for _, ec := range engines() {
			name := strings.TrimSuffix(filepath.Base(f), ".yaml")
			_, _, errs := def.LoadBytes(name+".yaml", raw, ec.eng, get0)
			if len(errs) == 0 {
				t.Errorf("%s/%s: accepted a broken config", ec.name, name)
				continue
			}
			var b strings.Builder
			for _, e := range errs {
				b.WriteString(e.Error() + "\n")
			}
			t.Logf("--- %s [%s]\n%s", name, ec.name, strings.TrimRight(b.String(), "\n"))
			if !strings.HasPrefix(errs[0].Error(), name+".yaml") {
				t.Errorf("%s/%s: error lacks file prefix: %v", ec.name, name, errs[0])
			}
		}
	}
	// runtime error: valid config, payload lacks a required field
	for _, ec := range engines() {
		set := loadPack(t, ec)
		_, err := set.Handle(def.Delivery{Kind: "webhook", Path: "/webhook/radarr",
			Headers: map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("tracearr:arr-fixture-pass"))},
			Body:    []byte(`{"eventType":"Grab","downloadId":"x"}`)})
		if err == nil {
			t.Errorf("%s: payload without movie accepted", ec.name)
		}
		t.Logf("--- runtime: missing body.movie [%s]\n%v", ec.name, err)
	}
}

func get0(string) string { return "x" }

// Hot reload: a failed reload keeps the old set serving; a good one swaps atomically under concurrent traffic.
func TestHotReload(t *testing.T) {
	for _, ec := range engines() {
		t.Run(ec.name, func(t *testing.T) {
			dir := t.TempDir()
			copyDir(t, "packs/"+ec.name, dir)
			var live def.Live
			start := time.Now()
			if err := live.Reload(dir, ec.eng, secret); err != nil {
				t.Fatal(err)
			}
			t.Logf("full pack compile (9 files): %v", time.Since(start))
			sc, _ := fixtures.Load("arr-movie-happy")
			d := delivery(sc.Event("grab"))

			var stop atomic.Bool
			var wg sync.WaitGroup
			var served, bad atomic.Int64
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for !stop.Load() {
						evs, err := live.Get().Handle(d)
						if err != nil || len(evs) != 1 {
							bad.Add(1)
						}
						served.Add(1)
					}
				}()
			}
			// 1. broken edit: rejected, old set keeps serving
			p := filepath.Join(dir, "radarr.yaml")
			orig, _ := os.ReadFile(p)
			os.WriteFile(p, []byte(strings.Replace(string(orig), "type: radarr.grab", "type: \"radarr.{{ nope }}\"", 1)), 0o644)
			if err := live.Reload(dir, ec.eng, secret); err == nil {
				t.Error("broken reload accepted")
			}
			// 2. good edit: new type visible
			os.WriteFile(p, []byte(strings.Replace(string(orig), "type: radarr.grab", "type: radarr.grabbed", 1)), 0o644)
			if err := live.Reload(dir, ec.eng, secret); err != nil {
				t.Error(err)
			}
			stop.Store(true)
			wg.Wait()
			evs, _ := live.Get().Handle(d)
			if len(evs) != 1 || evs[0].Type != "radarr.grabbed" {
				t.Errorf("edit not live: %+v", evs)
			}
			if bad.Load() != 0 {
				t.Errorf("%d bad responses during reloads (of %d)", bad.Load(), served.Load())
			}
			t.Logf("%d concurrent deliveries served across 2 reloads, 0 errors", served.Load())
		})
	}
}

func copyDir(t *testing.T, from, to string) {
	files, _ := filepath.Glob(from + "/*.yaml")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		os.WriteFile(filepath.Join(to, filepath.Base(f)), b, 0o644)
	}
}

// ---- benchmarks ----

func benchDeliveries() []def.Delivery {
	var out []def.Delivery
	for _, sn := range scenarios {
		sc, _ := fixtures.Load(sn.name)
		for _, fe := range sc.Events {
			if fe.Kind != fixtures.KindControl {
				out = append(out, delivery(fe))
			}
		}
	}
	return out
}

// BenchmarkHandle: auth + JSON decode + definition, all deliveries of scenarios a-g (per-event metric).
func BenchmarkHandle(b *testing.B) {
	ds := benchDeliveries()
	for _, ec := range engines() {
		set := loadPack(b, ec)
		b.Run(ec.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for _, d := range ds {
					if _, err := set.Handle(d); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(ds))/1000, "µs/event")
		})
	}
}

// BenchmarkJSONOnly: the decode every option pays.
func BenchmarkJSONOnly(b *testing.B) {
	ds := benchDeliveries()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for _, d := range ds {
			var v any
			json.Unmarshal(d.Body, &v)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(ds))/1000, "µs/event")
}

// BenchmarkEvalOnly: definition evaluation on a pre-decoded body (the expression cost, no JSON, no auth).
func BenchmarkEvalOnly(b *testing.B) {
	for _, c := range []struct{ sc, ev, src string }{
		{"arr-movie-happy", "grab", "radarr"},
		{"arr-series-season-pack", "grab", "sonarr"},
		{"github-pr-to-deploy", "ci-completed", "github"},
	} {
		sc, _ := fixtures.Load(c.sc)
		fe := sc.Event(c.ev)
		d := delivery(fe)
		var body any
		json.Unmarshal(d.Body, &body)
		h := map[string]string{}
		for k, v := range fe.Headers {
			h[strings.ToLower(k)] = v
		}
		for _, ec := range engines() {
			set := loadPack(b, ec)
			var src *def.Source
			for _, s := range set.Sources {
				if s.Name == c.src {
					src = s
				}
			}
			b.Run(ec.name+"/"+c.sc+"/"+c.ev, func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if _, err := src.Eval(body, h, d); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// BenchmarkLoadPack: parse + type-check + compile all 9 definitions.
func BenchmarkLoadPack(b *testing.B) {
	for _, ec := range engines() {
		b.Run(ec.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				e := ec
				if ec.name == "cel" { // fresh env cache, like a cold start
					e = engines()[0]
				}
				if _, err := def.LoadDir("packs/"+ec.name, e.eng, secret); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

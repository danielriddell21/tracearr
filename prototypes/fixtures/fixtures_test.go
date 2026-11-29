package fixtures

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var wantScenarios = map[string]string{
	"a": "arr-movie-happy", "b": "arr-series-season-pack", "c": "arr-upgrade",
	"d": "arr-restart-midflow", "e": "arr-out-of-order-dup", "f": "arr-multi-day",
	"g": "github-pr-to-deploy", "h": "network-arr-grab",
}

func TestAllScenariosPresent(t *testing.T) {
	names, err := Names()
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	for letter, n := range wantScenarios {
		if !have[n] {
			t.Errorf("(%s) %s missing", letter, n)
		}
	}
}

func TestScenariosWellFormed(t *testing.T) {
	names, _ := Names()
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			sc, err := Load(name)
			if err != nil {
				t.Fatal(err)
			}
			ids := map[string]bool{}
			for i, e := range sc.Events {
				if e.ID == "" || ids[e.ID] {
					t.Errorf("event %d: empty or duplicate id %q", i, e.ID)
				}
				ids[e.ID] = true
				if e.At.IsZero() || e.Source == "" {
					t.Errorf("%s: missing at/source", e.ID)
				}
				switch e.Kind {
				case KindWebhook, KindScript:
					if e.Path == "" {
						t.Errorf("%s: webhook/script without path", e.ID)
					}
				case KindPoll, KindNetwork, KindControl:
				default:
					t.Errorf("%s: bad kind %q", e.ID, e.Kind)
				}
				wb, err := e.WireBody()
				if err != nil || len(wb) == 0 {
					t.Errorf("%s: wire body: %v", e.ID, err)
				}
				checkPayload(t, e, wb)
			}
			checkExpectedRefs(t, sc, ids)
		})
	}
}

// checkPayload checks the source-specific basics that a parser keys off.
func checkPayload(t *testing.T, e FixtureEvent, wb []byte) {
	t.Helper()
	var m map[string]any
	_ = json.Unmarshal(wb, &m)
	switch e.Source {
	case "radarr", "sonarr":
		if e.Kind == KindWebhook {
			if m["eventType"] == nil {
				t.Errorf("%s: no eventType", e.ID)
			}
			auth := e.HeaderCI("Authorization")
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Basic "))
			if err != nil || string(raw) != "tracearr:arr-fixture-pass" {
				t.Errorf("%s: bad basic auth %q", e.ID, auth)
			}
		}
	case "overseerr":
		if m["notification_type"] == nil {
			t.Errorf("%s: no notification_type", e.ID)
		}
	case "sabnzbd", "nzbget":
		if m["download_id"] == "" || m["event"] == nil {
			t.Errorf("%s: script body lacks event/download_id", e.ID)
		}
		if _, err := time.Parse(time.RFC3339, m["ts"].(string)); err != nil {
			t.Errorf("%s: ts: %v", e.ID, err)
		}
	case "github":
		if err := VerifyGitHub(e, GitHubSecret); err != nil {
			t.Errorf("%s: %v", e.ID, err)
		}
	case "net-tap":
		for _, k := range []string{"conn", "request", "response"} {
			if m[k] == nil {
				t.Errorf("%s: network body lacks %s", e.ID, k)
			}
		}
	case "harness":
		if m["action"] != "restart" {
			t.Errorf("%s: unknown control %v", e.ID, m["action"])
		}
	}
}

func checkExpectedRefs(t *testing.T, sc *Scenario, ids map[string]bool) {
	t.Helper()
	ref := func(what string, v any) {
		if v == nil {
			return
		}
		if s, ok := v.(string); !ok || !ids[s] {
			t.Errorf("expected.json: %s references unknown event %v", what, v)
		}
	}
	traces, _ := sc.Expected["traces"].([]any)
	if len(traces) == 0 {
		t.Error("expected.json: no traces")
	}
	spanIDs := map[string]bool{}
	for _, tr := range traces {
		trm := tr.(map[string]any)
		for _, sp := range trm["spans"].([]any) {
			s := sp.(map[string]any)
			spanIDs[trm["id"].(string)+"."+s["id"].(string)] = true
			ref(s["id"].(string)+".start_event", s["start_event"])
			ref(s["id"].(string)+".end_event", s["end_event"])
			evs, _ := s["events"].([]any)
			for _, ev := range evs {
				ref("span event", ev.(map[string]any)["at_event"])
			}
		}
	}
	links, _ := sc.Expected["links"].([]any)
	for _, l := range links {
		lm := l.(map[string]any)
		for _, k := range []string{"from", "to"} {
			if !spanIDs[lm[k].(string)] {
				t.Errorf("link %s %v unknown", k, lm[k])
			}
		}
	}
	for _, k := range []string{"dropped_events", "control_events"} {
		vs, _ := sc.Expected[k].([]any)
		for _, v := range vs {
			ref(k, v)
		}
	}
}

func TestGitHubSignatureRejectsTamper(t *testing.T) {
	sc, err := Load("github-pr-to-deploy")
	if err != nil {
		t.Fatal(err)
	}
	e := sc.Event("pr-merged")
	if err := VerifyGitHub(e, GitHubSecret); err != nil {
		t.Fatalf("valid sig rejected: %v", err)
	}
	if VerifyGitHub(e, "wrong-secret") == nil {
		t.Error("wrong secret accepted")
	}
	e.Body = json.RawMessage(strings.Replace(string(e.Body), `"merged": true`, `"merged": false`, 1))
	if VerifyGitHub(e, GitHubSecret) == nil {
		t.Error("tampered body accepted")
	}
}

func TestNetworkSecretsPresentInInput(t *testing.T) {
	// The secrets that must not leak have to actually be in the input, or the
	// invariant is vacuous.
	sc, _ := Load("network-arr-grab")
	all := ""
	for _, e := range sc.Events {
		all += string(e.Body)
	}
	for _, s := range sc.Expected["secrets_must_not_leak"].([]any) {
		if !strings.Contains(all, s.(string)) {
			t.Errorf("secret %v not in fixture input", s)
		}
	}
}

func TestEventKeyHelpers(t *testing.T) {
	e := Event{Keys: []Key{{"media.episode", "S02E01"}, {"download.id", "x"}, {"media.episode", "S02E02"}}}
	if e.Key("download.id") != "x" || len(e.KeyAll("media.episode")) != 2 || e.Key("nope") != "" {
		t.Fatal("key helpers")
	}
}

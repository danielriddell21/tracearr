package fixtures

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// FixtureEvent is one entry of a scenario's events.json, in delivery order.
type FixtureEvent struct {
	ID      string            `json:"id"`
	At      time.Time         `json:"at"`     // source timestamp (RFC3339)
	Source  string            `json:"source"` // overseerr, radarr, sonarr, sabnzbd, nzbget, github, net-tap, harness
	Kind    string            `json:"kind"`   // webhook | script | poll | network | control
	Path    string            `json:"path,omitempty"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
	Note    string            `json:"note,omitempty"`
}

// Kinds that are valid in a fixture.
const (
	KindWebhook = "webhook"
	KindScript  = "script"
	KindPoll    = "poll"
	KindNetwork = "network"
	KindControl = "control"
)

// WireBody returns the exact bytes that the app puts on the wire (and that
// signatures cover). If body is a JSON string, the bytes are the string's
// value verbatim, as for multipart, XML or form bodies. Otherwise the bytes
// are the compact form of the JSON value, with key order preserved.
func (e FixtureEvent) WireBody() ([]byte, error) {
	b := bytes.TrimSpace(e.Body)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, err
		}
		return []byte(s), nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Scenario is a loaded fixture directory.
type Scenario struct {
	Name     string
	Dir      string
	Events   []FixtureEvent
	Expected map[string]any // expected.json, decoded generically; see README.md for the schema
}

// Dir returns the absolute path of fixtures/scenarios, found from this
// source file's location. That makes it work from a replace'd module or from
// a copied file kept in the same layout. Set TRACEARR_FIXTURES to override it.
func Dir() string {
	if d := os.Getenv("TRACEARR_FIXTURES"); d != "" {
		return d
	}
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "scenarios")
}

// Names lists the scenario directory names in sorted order.
func Names() ([]string, error) {
	ents, err := os.ReadDir(Dir())
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// Load reads the named scenario, e.g. "arr-movie-happy".
func Load(name string) (*Scenario, error) {
	dir := filepath.Join(Dir(), name)
	sc := &Scenario{Name: name, Dir: dir}
	raw, err := os.ReadFile(filepath.Join(dir, "events.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &sc.Events); err != nil {
		return nil, fmt.Errorf("%s/events.json: %w", name, err)
	}
	raw, err = os.ReadFile(filepath.Join(dir, "expected.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &sc.Expected); err != nil {
		return nil, fmt.Errorf("%s/expected.json: %w", name, err)
	}
	return sc, nil
}

// Event returns the fixture event with the given id. It panics if there is none,
// which in fixture tests is a test bug.
func (s *Scenario) Event(id string) FixtureEvent {
	for _, e := range s.Events {
		if e.ID == id {
			return e
		}
	}
	panic("fixtures: no event " + id + " in " + s.Name)
}

// GitHubSecret is the documented test secret the github fixture is signed with.
const GitHubSecret = "tracearr-fixture-secret"

// VerifyGitHub checks X-Hub-Signature-256 (and X-Hub-Signature, if present)
// against the wire body.
func VerifyGitHub(e FixtureEvent, secret string) error {
	body, err := e.WireBody()
	if err != nil {
		return err
	}
	check := func(hdr, prefix string, mac []byte) error {
		got, ok := e.Headers[hdr]
		if !ok {
			return fmt.Errorf("missing %s", hdr)
		}
		want := prefix + hex.EncodeToString(mac)
		if !hmac.Equal([]byte(got), []byte(want)) {
			return fmt.Errorf("%s mismatch: got %s want %s", hdr, got, want)
		}
		return nil
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	if err := check("X-Hub-Signature-256", "sha256=", m.Sum(nil)); err != nil {
		return err
	}
	if _, ok := e.Headers["X-Hub-Signature"]; ok {
		m1 := hmac.New(sha1.New, []byte(secret))
		m1.Write(body)
		return check("X-Hub-Signature", "sha1=", m1.Sum(nil))
	}
	return nil
}

// HeaderCI looks a header up case-insensitively.
func (e FixtureEvent) HeaderCI(name string) string {
	for k, v := range e.Headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

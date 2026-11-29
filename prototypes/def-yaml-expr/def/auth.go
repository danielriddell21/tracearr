package def

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strconv"
	"strings"
	"time"
)

var ErrUnauthorized = errors.New("unauthorized")

// verifier checks one delivery. headers keys are lower-case.
type verifier func(headers map[string]string, body []byte, now time.Time) error

func unauthorized(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUnauthorized, fmt.Sprintf(format, a...))
}

// buildAuth validates an AuthSpec and returns its verifier. All errors here
// are load-time errors, so a typo in a preset never reaches runtime.
func buildAuth(a AuthSpec, secret func(string) string) (verifier, error) {
	whenEmpty := a.WhenSecretEmpty
	switch whenEmpty {
	case "":
		whenEmpty = "reject"
	case "reject", "skip":
	default:
		return nil, fmt.Errorf("auth.when_secret_empty: %q is not one of reject, skip", whenEmpty)
	}
	secrets := func() [][]byte {
		var out [][]byte
		for _, name := range a.SecretEnv {
			if v := secret(name); v != "" {
				out = append(out, []byte(v))
			}
		}
		return out
	}
	emptyGuard := func(have bool, v verifier) verifier {
		if have {
			return v
		}
		if whenEmpty == "skip" {
			return func(map[string]string, []byte, time.Time) error { return nil }
		}
		return func(map[string]string, []byte, time.Time) error {
			return unauthorized("no secret configured (when_secret_empty: reject)")
		}
	}
	unused := func(preset string, fields map[string]bool) error {
		for name, set := range fields {
			if set {
				return fmt.Errorf("auth.%s is not valid for preset %q", name, preset)
			}
		}
		return nil
	}

	switch a.Preset {
	case "", "none":
		if len(a.SecretEnv) > 0 || a.UsernameEnv != "" {
			return nil, fmt.Errorf("auth: secrets configured but preset is %q", a.Preset)
		}
		return func(map[string]string, []byte, time.Time) error { return nil }, nil

	case "bearer":
		if err := unused("bearer", map[string]bool{"algorithm": a.Algorithm != "", "encoding": a.Encoding != "", "username_env": a.UsernameEnv != ""}); err != nil {
			return nil, err
		}
		if len(a.SecretEnv) == 0 {
			return nil, errors.New("auth.secret_env is required for preset bearer")
		}
		hdr := strings.ToLower(or(a.Header, "Authorization"))
		prefix := "Bearer "
		if a.Prefix != nil {
			prefix = *a.Prefix
		}
		ss := secrets()
		return emptyGuard(len(ss) > 0, func(h map[string]string, _ []byte, _ time.Time) error {
			got, ok := strings.CutPrefix(h[hdr], prefix)
			if !ok {
				return unauthorized("missing %s %q token", hdr, strings.TrimSpace(prefix))
			}
			for _, s := range ss {
				if subtle.ConstantTimeCompare([]byte(got), s) == 1 {
					return nil
				}
			}
			return unauthorized("bearer token mismatch")
		}), nil

	case "basic":
		if a.UsernameEnv == "" || a.PasswordEnv == "" {
			return nil, errors.New("auth: preset basic needs username_env and password_env")
		}
		u, p := secret(a.UsernameEnv), secret(a.PasswordEnv)
		want := []byte("Basic " + base64.StdEncoding.EncodeToString([]byte(u+":"+p)))
		return emptyGuard(u != "" && p != "", func(h map[string]string, _ []byte, _ time.Time) error {
			if subtle.ConstantTimeCompare([]byte(h["authorization"]), want) != 1 {
				return unauthorized("basic credentials mismatch")
			}
			return nil
		}), nil

	case "standard-webhooks":
		// https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md
		std := a
		std.Preset = "hmac"
		std.Header = or(a.Header, "webhook-signature")
		std.IDHeader = or(a.IDHeader, "webhook-id")
		std.TimestampHeader = or(a.TimestampHeader, "webhook-timestamp")
		std.SignedContent = or(a.SignedContent, "{id}.{ts}.{body}")
		std.Algorithm = or(a.Algorithm, "sha256")
		std.Encoding = or(a.Encoding, "base64")
		std.Separator = or(a.Separator, " ")
		std.SecretEncoding = or(a.SecretEncoding, "whsec")
		std.Tolerance = or(a.Tolerance, "5m")
		if a.Prefix == nil {
			v := "v1,"
			std.Prefix = &v
		}
		return buildAuth(std, secret)

	case "hmac":
		if len(a.SecretEnv) == 0 {
			return nil, errors.New("auth.secret_env is required for preset hmac")
		}
		if a.Header == "" {
			return nil, errors.New("auth.header is required for preset hmac")
		}
		var newHash func() hash.Hash
		switch or(a.Algorithm, "sha256") {
		case "sha1":
			newHash = sha1.New
		case "sha256":
			newHash = sha256.New
		case "sha512":
			newHash = sha512.New
		default:
			return nil, fmt.Errorf("auth.algorithm: %q is not one of sha1, sha256, sha512", a.Algorithm)
		}
		var decode func(string) ([]byte, error)
		switch or(a.Encoding, "hex") {
		case "hex":
			decode = hex.DecodeString
		case "base64":
			decode = base64.StdEncoding.DecodeString
		default:
			return nil, fmt.Errorf("auth.encoding: %q is not one of hex, base64", a.Encoding)
		}
		tmpl := or(a.SignedContent, "{body}")
		if strings.Contains(tmpl, "{ts}") && a.TimestampHeader == "" {
			return nil, errors.New("auth.signed_content uses {ts} but auth.timestamp_header is not set")
		}
		if strings.Contains(tmpl, "{id}") && a.IDHeader == "" {
			return nil, errors.New("auth.signed_content uses {id} but auth.id_header is not set")
		}
		if !strings.Contains(tmpl, "{body}") {
			return nil, errors.New("auth.signed_content must contain {body}")
		}
		var tol time.Duration
		if a.Tolerance != "" {
			d, err := time.ParseDuration(a.Tolerance)
			if err != nil {
				return nil, fmt.Errorf("auth.tolerance: %v", err)
			}
			tol = d
		}
		var keys [][]byte
		for _, s := range secrets() {
			switch or(a.SecretEncoding, "raw") {
			case "raw":
				keys = append(keys, s)
			case "base64", "whsec":
				k, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(string(s), "whsec_"))
				if err != nil {
					return nil, fmt.Errorf("auth: secret is not valid base64: %v", err)
				}
				keys = append(keys, k)
			default:
				return nil, fmt.Errorf("auth.secret_encoding: %q is not one of raw, base64, whsec", a.SecretEncoding)
			}
		}
		prefix := ""
		if a.Prefix != nil {
			prefix = *a.Prefix
		}
		hdr, tsHdr, idHdr := strings.ToLower(a.Header), strings.ToLower(a.TimestampHeader), strings.ToLower(a.IDHeader)
		return emptyGuard(len(keys) > 0, func(h map[string]string, body []byte, now time.Time) error {
			raw, ok := h[hdr]
			if !ok {
				return unauthorized("missing %s", a.Header)
			}
			content := tmpl
			if tsHdr != "" {
				ts := h[tsHdr]
				sec, err := strconv.ParseInt(ts, 10, 64)
				if err != nil {
					return unauthorized("bad %s %q", a.TimestampHeader, ts)
				}
				if tol > 0 {
					if d := now.Sub(time.Unix(sec, 0)); d > tol || d < -tol {
						return unauthorized("timestamp outside tolerance (%s)", d.Round(time.Second))
					}
				}
				content = strings.ReplaceAll(content, "{ts}", ts)
			}
			if idHdr != "" {
				content = strings.ReplaceAll(content, "{id}", h[idHdr])
			}
			pre, post, _ := strings.Cut(content, "{body}")
			sigs := []string{raw}
			if a.Separator != "" {
				sigs = strings.Split(raw, a.Separator)
			}
			for _, key := range keys {
				m := hmac.New(newHash, key)
				m.Write([]byte(pre))
				m.Write(body)
				m.Write([]byte(post))
				want := m.Sum(nil)
				for _, s := range sigs {
					v, ok := strings.CutPrefix(strings.TrimSpace(s), prefix)
					if !ok {
						continue
					}
					got, err := decode(v)
					if err == nil && hmac.Equal(got, want) {
						return nil
					}
				}
			}
			return unauthorized("%s does not verify", a.Header)
		}), nil
	}
	return nil, fmt.Errorf("auth.preset: %q is not one of none, bearer, basic, hmac, standard-webhooks", a.Preset)
}

func or(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

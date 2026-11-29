package deflayered

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"path/filepath"
	"strings"
)

// Auth is presets only (research 04 §4.2), plus a WASM escape hatch.
type AuthSpec struct {
	Preset      string    `yaml:"preset"` // none | bearer | basic | hmac
	SecretEnv   string    `yaml:"secret_env"`
	UserEnv     string    `yaml:"user_env"`
	Signatures  []SigSpec `yaml:"signatures"` // hmac preset: every listed header is checked
	WASM        string    `yaml:"wasm"`       // escape hatch: module exporting verify()
	WASMLimits  Limits    `yaml:"wasm_limits"`
	WASMReuse   bool      `yaml:"wasm_reuse"` // keep one instance warm instead of one per call
}

type SigSpec struct {
	Header    string `yaml:"header"`
	Algorithm string `yaml:"algorithm"` // sha256 | sha1
	Prefix    string `yaml:"prefix"`
	Required  bool   `yaml:"required"`
}

type authenticator interface{ verify(d *Delivery) error }

type authFunc func(d *Delivery) error

func (f authFunc) verify(d *Delivery) error { return f(d) }

func header(d *Delivery, name string) (string, bool) {
	for k, v := range d.Headers {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

func buildAuth(a AuthSpec, dir string, secrets map[string]string) (authenticator, error) {
	secret := secrets[a.SecretEnv]
	if a.WASM != "" {
		return newWasmAuth(filepath.Join(dir, a.WASM), secret, a.WASMLimits, a.WASMReuse)
	}
	switch a.Preset {
	case "", "none":
		return authFunc(func(*Delivery) error { return nil }), nil
	case "bearer":
		want := "Bearer " + secret
		return authFunc(func(d *Delivery) error {
			got, _ := header(d, "Authorization")
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				return fmt.Errorf("bad bearer token")
			}
			return nil
		}), nil
	case "basic":
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(secrets[a.UserEnv]+":"+secret))
		return authFunc(func(d *Delivery) error {
			got, _ := header(d, "Authorization")
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				return fmt.Errorf("bad basic credentials")
			}
			return nil
		}), nil
	case "hmac":
		if secret == "" {
			return nil, fmt.Errorf("hmac preset needs %s", a.SecretEnv)
		}
		sigs := a.Signatures
		return authFunc(func(d *Delivery) error {
			for _, s := range sigs {
				got, ok := header(d, s.Header)
				if !ok {
					if s.Required {
						return fmt.Errorf("missing %s", s.Header)
					}
					continue
				}
				var mk func() hash.Hash
				switch s.Algorithm {
				case "sha1":
					mk = sha1.New
				default:
					mk = sha256.New
				}
				m := hmac.New(mk, []byte(secret))
				m.Write(d.Body)
				raw, err := hex.DecodeString(strings.TrimPrefix(got, s.Prefix))
				if err != nil || !strings.HasPrefix(got, s.Prefix) || !hmac.Equal(raw, m.Sum(nil)) {
					return fmt.Errorf("%s mismatch", s.Header)
				}
			}
			return nil
		}), nil
	}
	return nil, fmt.Errorf("unknown auth preset %q", a.Preset)
}

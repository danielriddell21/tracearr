package netcap

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const redacted = "REDACTED"

// Query/form parameter names that carry credentials in the *arr stack.
// SAB: apikey, ma_username, ma_password. Torznab/Newznab: apikey. Generic extras.
var secretParam = regexp.MustCompile(`(?i)^(apikey|api_key|api-key|ma_username|ma_password|password|passwd|pass|pwd|token|access_token|auth|authkey|passkey|secret|nzbkey|key|session|sid|x-plex-token|x-emby-token)$`)

// JSON object keys whose value is a credential. Matches apiKey, password,
// nzbPassword, X-Api-Key, accessToken, secret... but not "key" fields that
// are business data (e.g. "duplicate_key") - those are whitelisted below.
var secretJSONKey = regexp.MustCompile(`(?i)(pass(word)?|token|api_?key|secret|credential|authorization|cookie)`)
var notSecretJSONKey = regexp.MustCompile(`(?i)^(duplicate_key|sortKey|password_protected|has_password)$`)

// Headers that carry credentials. Everything else is still NOT exported by
// default: rules pick attributes explicitly (allow-list), this list only
// governs the debug/evidence dump.
var secretHeaders = []string{"Authorization", "Proxy-Authorization", "X-Api-Key", "Cookie", "Set-Cookie",
	"X-Plex-Token", "X-Emby-Token", "X-Emby-Authorization", "X-MediaBrowser-Token", "X-Transmission-Session-Id"}

// ScrubURL returns path?query with credential params replaced, nested URLs
// (SAB addurl name=https://indexer/api?...&apikey=..) scrubbed recursively,
// userinfo dropped, and NZBGet's "/user:pass/jsonrpc" path form redacted.
func ScrubURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	c := *u
	c.User = nil
	c.Path = scrubPath(c.Path)
	c.RawPath = ""
	c.RawQuery = scrubQuery(c.RawQuery)
	if c.Scheme == "" && c.Host == "" {
		return c.RequestURI()
	}
	return c.String()
}

var nzbgetPathAuth = regexp.MustCompile(`^/[^/]*:[^/]*/(jsonrpc|xmlrpc|jsonprpc)`)

func scrubPath(p string) string {
	if m := nzbgetPathAuth.FindStringSubmatchIndex(p); m != nil {
		return "/" + redacted + ":" + redacted + "/" + p[m[2]:]
	}
	return p
}

func scrubQuery(raw string) string {
	if raw == "" {
		return ""
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		// Unparseable query: drop it entirely rather than risk a leak.
		return redacted
	}
	for k, vs := range q {
		for i, v := range vs {
			switch {
			case secretParam.MatchString(k):
				vs[i] = redacted
			case strings.Contains(v, "://") || strings.Contains(v, "?"):
				if nu, err := url.Parse(v); err == nil {
					vs[i] = ScrubURL(nu)
				}
			}
		}
	}
	return q.Encode() // note: re-encodes and sorts keys
}

// ScrubHeaders copies h with credential headers replaced.
func ScrubHeaders(h http.Header) http.Header {
	out := h.Clone()
	for _, k := range secretHeaders {
		if out.Get(k) != "" {
			out.Set(k, redacted)
		}
	}
	return out
}

// ScrubJSON redacts secret-looking keys anywhere in a JSON document, and the
// "value" of Sonarr/Radarr-style {"name":"apiKey","value":"..."} field arrays.
// Non-JSON input returns nil (callers must not export raw non-JSON bodies).
func ScrubJSON(b []byte) []byte {
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return nil
	}
	v = scrubValue(v)
	out, _ := json.Marshal(v)
	return out
}

func scrubValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if n, ok := t["name"].(string); ok && secretJSONKey.MatchString(n) && !notSecretJSONKey.MatchString(n) {
			if _, ok := t["value"]; ok {
				t["value"] = redacted
			}
		}
		for k, vv := range t {
			if secretJSONKey.MatchString(k) && !notSecretJSONKey.MatchString(k) {
				if s, ok := vv.(string); ok && s == "" {
					continue
				}
				t[k] = redacted
				continue
			}
			t[k] = scrubValue(vv)
		}
	case []any:
		for i := range t {
			t[i] = scrubValue(t[i])
		}
	}
	return v
}

var nzbPasswordMeta = regexp.MustCompile(`(?i)(<meta\s+type="password"\s*>)[^<]*(</meta>)`)

// ScrubNZB redacts <meta type="password"> in NZB XML.
func ScrubNZB(b []byte) []byte {
	return nzbPasswordMeta.ReplaceAll(b, []byte("${1}"+redacted+"${2}"))
}

// Secrets collects the credential VALUES present in an exchange (query params,
// nested URL params, auth headers, Basic-auth user/pass, NZBGet path auth,
// secret JSON fields, NZB password meta). The engine uses them as a taint
// list: any emitted event containing one of these strings is redacted and
// counted (defence in depth on top of the allow-listed extraction).
func Secrets(x *Exchange) []string {
	var out []string
	add := func(s string) {
		if len(s) >= 4 && s != redacted {
			out = append(out, s)
		}
	}
	var walkQuery func(raw string)
	walkQuery = func(raw string) {
		q, _ := url.ParseQuery(raw)
		for k, vs := range q {
			for _, v := range vs {
				if secretParam.MatchString(k) {
					add(v)
				} else if nu, err := url.Parse(v); err == nil && nu.RawQuery != "" {
					walkQuery(nu.RawQuery)
				}
			}
		}
	}
	if x.Req.URL != nil {
		walkQuery(x.Req.URL.RawQuery)
		// Usernames are NOT taint values: NZBGet's default user is "nzbget",
		// which is also the app name, so tainting it corrupted every event
		// (found by TestLiveTap_NZBGetAppend_Synthetic). Usernames are still
		// scrubbed from URLs/headers by ScrubURL/ScrubHeaders.
		if x.Req.URL.User != nil {
			p, _ := x.Req.URL.User.Password()
			add(p)
		}
		if m := regexp.MustCompile(`^/([^/:]*):([^/]*)/(jsonrpc|xmlrpc|jsonprpc)`).FindStringSubmatch(x.Req.URL.Path); m != nil {
			add(m[2]) // password only; see above
		}
	}
	for _, h := range []http.Header{x.Req.Headers, x.Resp.Headers} {
		for _, k := range secretHeaders {
			for _, v := range h.Values(k) {
				add(v)
				if f := strings.Fields(v); len(f) == 2 {
					add(f[1])
					if strings.EqualFold(f[0], "Basic") {
						if dec, err := base64.StdEncoding.DecodeString(f[1]); err == nil {
							_, p, _ := strings.Cut(string(dec), ":")
							add(p) // password only; see above
						}
					}
				}
			}
		}
	}
	for _, b := range [][]byte{x.Req.Body, x.Resp.Body} {
		collectJSONSecrets(b, add)
		for _, m := range nzbPasswordMeta.FindAllSubmatch(b, -1) {
			_ = m
		}
		for _, m := range regexp.MustCompile(`(?i)<meta\s+type="password"\s*>([^<]*)</meta>`).FindAllSubmatch(b, -1) {
			add(string(m[1]))
		}
	}
	if strings.HasPrefix(x.Req.Headers.Get("Content-Type"), "application/x-www-form-urlencoded") {
		walkQuery(string(x.Req.Body))
	}
	return out
}

func collectJSONSecrets(b []byte, add func(string)) {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return
	}
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if n, ok := t["name"].(string); ok && secretJSONKey.MatchString(n) && !notSecretJSONKey.MatchString(n) {
				if s, ok := t["value"].(string); ok {
					add(s)
				}
			}
			for k, vv := range t {
				if s, ok := vv.(string); ok && secretJSONKey.MatchString(k) && !notSecretJSONKey.MatchString(k) {
					add(s)
					continue
				}
				walk(vv)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
}

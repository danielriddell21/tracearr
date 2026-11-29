package defstar

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"

	starjson "go.starlark.net/lib/json"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

// Builtins is the predeclared environment every pack (and every pack test)
// sees. There is deliberately no os/http/file module: a pack can only compute
// over the request it is handed, its own constants, and secrets the host
// injected.
//
//	json.encode/decode            go.starlark.net/lib/json
//	time.parse_time/...           go.starlark.net/lib/time
//	hmac.sha256(key,msg) -> hex   hmac.sha1(...), hmac.equal(a,b) (constant time)
//	base64.encode/decode
//	secret(name) -> string        host-injected config secret ("" if unset)
//	event(type=, keys=, attrs=, id=, time=)   one normalised Event
func Builtins(secrets map[string]string) starlark.StringDict {
	return starlark.StringDict{
		"json":   starjson.Module,
		"time":   startime.Module,
		"struct": starlark.NewBuiltin("struct", starlarkstruct.Make),
		"hmac": &starlarkstruct.Module{Name: "hmac", Members: starlark.StringDict{
			"sha256": macFn("sha256", sha256.New),
			"sha1":   macFn("sha1", sha1.New),
			"equal": starlark.NewBuiltin("hmac.equal", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
				var a, c string
				if err := starlark.UnpackPositionalArgs(b.Name(), args, kw, 2, &a, &c); err != nil {
					return nil, err
				}
				return starlark.Bool(subtle.ConstantTimeCompare([]byte(a), []byte(c)) == 1), nil
			}),
		}},
		"base64": &starlarkstruct.Module{Name: "base64", Members: starlark.StringDict{
			"encode": starlark.NewBuiltin("base64.encode", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
				var s string
				if err := starlark.UnpackPositionalArgs(b.Name(), args, kw, 1, &s); err != nil {
					return nil, err
				}
				return starlark.String(base64.StdEncoding.EncodeToString([]byte(s))), nil
			}),
			"decode": starlark.NewBuiltin("base64.decode", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
				var s string
				if err := starlark.UnpackPositionalArgs(b.Name(), args, kw, 1, &s); err != nil {
					return nil, err
				}
				out, err := base64.StdEncoding.DecodeString(s)
				if err != nil {
					return nil, fmt.Errorf("base64.decode: %v", err)
				}
				return starlark.String(out), nil
			}),
		}},
		"secret": starlark.NewBuiltin("secret", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
			var name string
			if err := starlark.UnpackPositionalArgs(b.Name(), args, kw, 1, &name); err != nil {
				return nil, err
			}
			return starlark.String(secrets[name]), nil
		}),
		"event": starlark.NewBuiltin("event", makeEvent),
	}
}

func macFn(name string, h func() hash.Hash) *starlark.Builtin {
	return starlark.NewBuiltin("hmac."+name, func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
		var key, msg string
		if err := starlark.UnpackPositionalArgs(b.Name(), args, kw, 2, &key, &msg); err != nil {
			return nil, err
		}
		m := hmac.New(h, []byte(key))
		m.Write([]byte(msg))
		return starlark.String(hex.EncodeToString(m.Sum(nil))), nil
	})
}

var eventCtor = starlark.String("event")

// makeEvent validates the shape eagerly so a pack author gets the error at
// the call site (with a Starlark backtrace) rather than later in Go.
func makeEvent(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kw []starlark.Tuple) (starlark.Value, error) {
	var (
		typ   string
		keys  = starlark.NewDict(0)
		attrs = starlark.NewDict(0)
		id    string
		t     starlark.Value = starlark.None
	)
	if err := starlark.UnpackArgs(b.Name(), args, kw, "type", &typ, "keys?", &keys, "attrs?", &attrs, "id?", &id, "time?", &t); err != nil {
		return nil, err
	}
	if typ == "" {
		return nil, fmt.Errorf("event: type must not be empty")
	}
	if t != starlark.None {
		if _, ok := t.(startime.Time); !ok {
			return nil, fmt.Errorf("event: time must be a time.time, got %s", t.Type())
		}
	}
	return starlarkstruct.FromStringDict(eventCtor, starlark.StringDict{
		"type": starlark.String(typ), "keys": keys, "attrs": attrs, "id": starlark.String(id), "time": t,
	}), nil
}

//go:build !nostarlark

package deflayered

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

// Layer 2: Starlark hooks. A hook defines handle(req) and returns a list of dicts
// {"type", "id", "keys": {name: value|list}, "attrs": {name: value}} (or None / [] for "drop").
// req is a struct: body, headers, kind, path, vars (the YAML layer's vars, already evaluated).
// No I/O, no load(); limits: execution steps + wall-clock cancel. Starlark has no memory cap.

type starlarkHook struct {
	file   string
	handle *starlark.Function
}

const defaultSteps = 1_000_000
const defaultTimeout = 100 * time.Millisecond

func newStarlarkHook(rs RuleSpec, dir string) (*starlarkHook, error) {
	src, file := rs.Starlark, "inline:"+rs.Name+".star"
	if rs.StarlarkFile != "" {
		file = filepath.Join(dir, rs.StarlarkFile)
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		src = string(b)
	}
	th := &starlark.Thread{Name: "load " + file}
	th.SetMaxExecutionSteps(defaultSteps)
	globals, err := starlark.ExecFileOptions(&syntax.FileOptions{}, th, file, src, nil)
	if err != nil {
		return nil, err // compile errors carry file:line:col
	}
	globals.Freeze()
	fn, ok := globals["handle"].(*starlark.Function)
	if !ok {
		return nil, fmt.Errorf("%s: no handle(req) function", file)
	}
	return &starlarkHook{file: file, handle: fn}, nil
}

func (h *starlarkHook) call(env map[string]any, d *Delivery, lim Limits) ([]rawEvent, error) {
	steps, timeout := lim.Steps, lim.Timeout
	if steps == 0 {
		steps = defaultSteps
	}
	if timeout == 0 {
		timeout = defaultTimeout
	}
	th := &starlark.Thread{Name: h.file}
	th.SetMaxExecutionSteps(steps)
	timer := time.AfterFunc(timeout, func() { th.Cancel("timeout") })
	defer timer.Stop()

	req := starlarkstruct.FromStringDict(starlarkstruct.Default, starlark.StringDict{
		"body":    toStar(env["body"]),
		"headers": toStar(env["headers"]),
		"kind":    starlark.String(d.Kind),
		"path":    starlark.String(d.Path),
		"vars":    toStar(env["vars"]),
	})
	v, err := starlark.Call(th, h.handle, starlark.Tuple{req}, nil)
	if err != nil {
		if ee, ok := err.(*starlark.EvalError); ok {
			return nil, fmt.Errorf("%s", ee.Backtrace())
		}
		return nil, err
	}
	if v == starlark.None {
		return nil, nil
	}
	list, ok := v.(*starlark.List)
	if !ok {
		return nil, fmt.Errorf("handle() must return a list or None, got %s", v.Type())
	}
	var out []rawEvent
	for i := 0; i < list.Len(); i++ {
		dict, ok := list.Index(i).(*starlark.Dict)
		if !ok {
			return nil, fmt.Errorf("event %d: want dict, got %s", i, list.Index(i).Type())
		}
		var re rawEvent
		for _, it := range dict.Items() {
			k, _ := starlark.AsString(it[0])
			switch k {
			case "type":
				re.Type, _ = starlark.AsString(it[1])
			case "id":
				re.ID = fromStar(it[1])
			case "keys", "attrs":
				m, ok := it[1].(*starlark.Dict)
				if !ok {
					return nil, fmt.Errorf("event %d: %s must be a dict", i, k)
				}
				for _, p := range m.Items() {
					name, _ := starlark.AsString(p[0])
					if k == "keys" {
						re.Keys = append(re.Keys, kv{name, fromStar(p[1])})
					} else {
						re.Attrs = append(re.Attrs, kv{name, fromStar(p[1])})
					}
				}
			default:
				return nil, fmt.Errorf("event %d: unknown field %q", i, k)
			}
		}
		out = append(out, re)
	}
	return out, nil
}

func toStar(v any) starlark.Value {
	switch t := v.(type) {
	case nil:
		return starlark.None
	case bool:
		return starlark.Bool(t)
	case int64:
		return starlark.MakeInt64(t)
	case int:
		return starlark.MakeInt(t)
	case float64:
		return starlark.Float(t)
	case string:
		return starlark.String(t)
	case []any:
		l := make([]starlark.Value, len(t))
		for i, x := range t {
			l[i] = toStar(x)
		}
		return starlark.NewList(l)
	case map[string]any:
		d := starlark.NewDict(len(t))
		for k, x := range t {
			_ = d.SetKey(starlark.String(k), toStar(x))
		}
		return d
	}
	return starlark.String(fmt.Sprint(v))
}

func fromStar(v starlark.Value) any {
	switch t := v.(type) {
	case starlark.NoneType:
		return nil
	case starlark.Bool:
		return bool(t)
	case starlark.Int:
		i, _ := t.Int64()
		return i
	case starlark.Float:
		return float64(t)
	case starlark.String:
		return string(t)
	case *starlark.List:
		out := make([]any, t.Len())
		for i := range out {
			out[i] = fromStar(t.Index(i))
		}
		return out
	case starlark.Tuple:
		out := make([]any, len(t))
		for i := range t {
			out[i] = fromStar(t[i])
		}
		return out
	}
	return v.String()
}

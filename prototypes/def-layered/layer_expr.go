package deflayered

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"
)

// Layer 1: YAML + expr. Every leaf is an expr program over
// {body, headers, kind, path, rawhash, source, vars, item}.

type namedProg struct {
	name string
	prog *vm.Program
}

// Host helpers available to every expression. Kept deliberately small.
var exprFuncs = []expr.Option{
	// id(x): decimal string of a non-zero id, or nil ("" / 0 / "0" mean "absent").
	expr.Function("id", func(p ...any) (any, error) {
		s := scalarString(p[0])
		if s == "" || s == "0" {
			return nil, nil
		}
		return s, nil
	}),
	// num(x): int64 from a number or numeric string, nil when empty.
	expr.Function("num", func(p ...any) (any, error) {
		switch t := p[0].(type) {
		case nil:
			return nil, nil
		case int64:
			return t, nil
		case int:
			return int64(t), nil
		case float64:
			return int64(t), nil
		case string:
			if t == "" {
				return nil, nil
			}
			i, err := strconv.ParseInt(t, 10, 64)
			if err != nil {
				return nil, err
			}
			return i, nil
		}
		return nil, fmt.Errorf("num: unsupported %T", p[0])
	}),
	expr.Function("str", func(p ...any) (any, error) {
		if p[0] == nil {
			return nil, nil
		}
		return scalarString(p[0]), nil
	}),
	expr.Function("sprintf", func(p ...any) (any, error) {
		return fmt.Sprintf(p[0].(string), p[1:]...), nil
	}),
}

func compileExpr(src string) (*vm.Program, error) {
	opts := append([]expr.Option{expr.AllowUndefinedVariables()}, exprFuncs...)
	return expr.Compile(src, opts...)
}

func runExpr(p *vm.Program, env map[string]any) (any, error) {
	return expr.Run(p, env)
}

type rule struct {
	spec    RuleSpec
	whenP   *vm.Program
	typeP   *vm.Program
	forEach *vm.Program
	idP     *vm.Program
	keys    []namedProg
	attrs   []namedProg
	hook    *starlarkHook
}

func compileRule(rs RuleSpec, dir string) (*rule, error) {
	r := &rule{spec: rs}
	var err error
	if rs.When == "" {
		rs.When = "true"
	}
	if r.whenP, err = compileExpr(rs.When); err != nil {
		return nil, fmt.Errorf("when: %w", err)
	}
	if rs.Drop {
		return r, nil
	}
	if rs.Starlark != "" || rs.StarlarkFile != "" {
		r.hook, err = newStarlarkHook(rs, dir)
		return r, err
	}
	if r.typeP, err = compileExpr(rs.Type); err != nil {
		return nil, fmt.Errorf("type: %w", err)
	}
	if rs.ForEach != "" {
		if r.forEach, err = compileExpr(rs.ForEach); err != nil {
			return nil, fmt.Errorf("for_each: %w", err)
		}
	}
	if rs.ID != "" {
		if r.idP, err = compileExpr(rs.ID); err != nil {
			return nil, fmt.Errorf("id: %w", err)
		}
	}
	for i, k := range rs.Keys.Keys {
		p, err := compileExpr(rs.Keys.Vals[i])
		if err != nil {
			return nil, fmt.Errorf("keys.%s: %w", k, err)
		}
		r.keys = append(r.keys, namedProg{k, p})
	}
	for i, k := range rs.Attrs.Keys {
		p, err := compileExpr(rs.Attrs.Vals[i])
		if err != nil {
			return nil, fmt.Errorf("attrs.%s: %w", k, err)
		}
		r.attrs = append(r.attrs, namedProg{k, p})
	}
	return r, nil
}

func (r *rule) label(i int) string {
	if r.spec.Name != "" {
		return r.spec.Name
	}
	return strconv.Itoa(i)
}

func (r *rule) layer() string {
	if r.hook != nil {
		return "starlark"
	}
	return "expr"
}

func (r *rule) when(env map[string]any) (bool, error) {
	v, err := runExpr(r.whenP, env)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("when must be bool, got %T", v)
	}
	return b, nil
}

func (r *rule) produce(env map[string]any, d *Delivery) ([]rawEvent, error) {
	if r.hook != nil {
		return r.hook.call(env, d, r.spec.Limits)
	}
	items := []any{nil}
	if r.forEach != nil {
		v, err := runExpr(r.forEach, env)
		if err != nil {
			return nil, fmt.Errorf("for_each: %w", err)
		}
		list, ok := v.([]any)
		if !ok && v != nil {
			return nil, fmt.Errorf("for_each must be a list, got %T", v)
		}
		items = list
	}
	as := r.spec.As
	if as == "" {
		as = "item"
	}
	var out []rawEvent
	for _, it := range items {
		env[as] = it
		var re rawEvent
		t, err := runExpr(r.typeP, env)
		if err != nil {
			return nil, fmt.Errorf("type: %w", err)
		}
		re.Type, _ = t.(string)
		if r.idP != nil {
			if re.ID, err = runExpr(r.idP, env); err != nil {
				return nil, fmt.Errorf("id: %w", err)
			}
		}
		for _, k := range r.keys {
			v, err := runExpr(k.prog, env)
			if err != nil {
				return nil, fmt.Errorf("keys.%s: %w", k.name, err)
			}
			re.Keys = append(re.Keys, kv{k.name, v})
		}
		for _, a := range r.attrs {
			v, err := runExpr(a.prog, env)
			if err != nil {
				return nil, fmt.Errorf("attrs.%s: %w", a.name, err)
			}
			re.Attrs = append(re.Attrs, kv{a.name, v})
		}
		out = append(out, re)
	}
	delete(env, as)
	return out, nil
}

var _ = strings.ToLower

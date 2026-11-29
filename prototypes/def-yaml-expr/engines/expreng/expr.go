// Package expreng implements def.Engine with expr-lang/expr.
package expreng

import (
	"fmt"
	"reflect"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"

	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/def"
)

// MemoryBudget bounds allocations per evaluation (expr's unit).
const MemoryBudget = 100_000

type Engine struct{}

func New() *Engine { return &Engine{} }

func (*Engine) Name() string { return "expr" }

func sample(t def.VarType) any {
	switch t {
	case def.StringMap:
		return map[string]string{}
	case def.DynMap:
		return map[string]any{}
	case def.String:
		return ""
	}
	var x any
	return x
}

var funcs = []expr.Option{
	expr.Function("str", func(p ...any) (any, error) { return def.Str(p[0]), nil }, new(func(any) string)),
	// expr has no printf builtin; this is host-provided (CEL has "...".format()).
	expr.Function("sprintf", func(p ...any) (any, error) { return fmt.Sprintf(p[0].(string), p[1:]...), nil },
		new(func(string, ...any) string)),
}

type program struct{ p *vm.Program }

func (*Engine) Compile(src string, decls []def.Decl, want def.Kind) (def.Program, error) {
	env := map[string]any{}
	for _, d := range decls {
		env[d.Name] = sample(d.Type)
	}
	opts := append([]expr.Option{expr.Env(env)}, funcs...)
	switch want {
	case def.BoolKind:
		opts = append(opts, expr.AsBool())
	case def.ListKind:
		opts = append(opts, expr.AsKind(reflect.Slice))
	}
	p, err := expr.Compile(src, opts...)
	if err != nil {
		return nil, err
	}
	return program{p}, nil
}

func (p program) Eval(vars map[string]any) (any, error) {
	v, err := runBudget(p.p, vars)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func runBudget(p *vm.Program, env map[string]any) (any, error) {
	m := vm.VM{MemoryBudget: MemoryBudget}
	return m.Run(p, env)
}

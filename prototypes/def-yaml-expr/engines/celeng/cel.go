// Package celeng implements def.Engine with CEL (cel.dev/cel-go).
package celeng

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/ext"

	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/def"
)

// CostLimit bounds a single evaluation (CEL runtime cost units).
const CostLimit = 100_000

type Engine struct {
	mu   sync.Mutex
	envs map[string]*cel.Env
}

func New() *Engine { return &Engine{envs: map[string]*cel.Env{}} }

func (*Engine) Name() string { return "cel" }

func celType(t def.VarType) *cel.Type {
	switch t {
	case def.StringMap:
		return cel.MapType(cel.StringType, cel.StringType)
	case def.DynMap:
		return cel.MapType(cel.StringType, cel.DynType)
	case def.String:
		return cel.StringType
	}
	return cel.DynType
}

func (e *Engine) env(decls []def.Decl) (*cel.Env, error) {
	var key strings.Builder
	for _, d := range decls {
		fmt.Fprintf(&key, "%s:%d,", d.Name, d.Type)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if env, ok := e.envs[key.String()]; ok {
		return env, nil
	}
	opts := []cel.EnvOption{
		cel.OptionalTypes(),
		ext.Strings(),
		ext.Lists(),
		cel.Function("fmt", cel.Overload("fmt_string_list", []*cel.Type{cel.StringType, cel.ListType(cel.DynType)}, cel.StringType,
			cel.BinaryBinding(func(f, a ref.Val) ref.Val {
				l, _ := ToGo(a).([]any)
				return types.String(def.Fmt(string(f.(types.String)), l))
			}))),
		cel.Function("str", cel.Overload("str_dyn", []*cel.Type{cel.DynType}, cel.StringType,
			cel.UnaryBinding(func(v ref.Val) ref.Val { return types.String(def.Str(ToGo(v))) }))),
	}
	for _, d := range decls {
		opts = append(opts, cel.Variable(d.Name, celType(d.Type)))
	}
	env, err := cel.NewEnv(opts...)
	if err != nil {
		return nil, err
	}
	e.envs[key.String()] = env
	return env, nil
}

type program struct{ p cel.Program }

func (e *Engine) Compile(src string, decls []def.Decl, want def.Kind) (def.Program, error) {
	env, err := e.env(decls)
	if err != nil {
		return nil, err
	}
	ast, iss := env.Compile(src)
	if iss.Err() != nil {
		return nil, errors.New(iss.Err().Error())
	}
	out := ast.OutputType()
	switch want {
	case def.BoolKind:
		if !out.IsExactType(cel.BoolType) && !out.IsExactType(cel.DynType) {
			return nil, fmt.Errorf("expression must return bool, but its type is %s", out)
		}
	case def.ListKind:
		if out.Kind() != types.ListKind && !out.IsExactType(cel.DynType) {
			return nil, fmt.Errorf("expression must return a list, but its type is %s", out)
		}
	}
	p, err := env.Program(ast, cel.EvalOptions(cel.OptOptimize), cel.CostLimit(CostLimit))
	if err != nil {
		return nil, err
	}
	return program{p}, nil
}

func (p program) Eval(vars map[string]any) (any, error) {
	v, _, err := p.p.Eval(vars)
	if err != nil {
		return nil, err
	}
	return ToGo(v), nil
}

var anySlice = reflect.TypeOf([]any{})

// ToGo converts a CEL value to plain Go; optional.none becomes nil.
func ToGo(v ref.Val) any {
	switch x := v.(type) {
	case *types.Optional:
		if !x.HasValue() {
			return nil
		}
		return ToGo(x.GetValue())
	case types.Null:
		return nil
	case types.Int:
		return int64(x)
	case types.Uint:
		return int64(x)
	case types.Double:
		return float64(x)
	case types.String:
		return string(x)
	case types.Bool:
		return bool(x)
	case traits.Lister:
		n := int(x.Size().(types.Int))
		out := make([]any, n)
		for i := 0; i < n; i++ {
			out[i] = ToGo(x.Get(types.Int(i)))
		}
		return out
	}
	return v.Value()
}

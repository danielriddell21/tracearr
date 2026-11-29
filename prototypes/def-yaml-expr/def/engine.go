// Package def is the engine-independent half of the YAML source-definition
// prototype: the YAML schema, typed auth presets, routing and the evaluation
// loop. Expression leaves are compiled by a pluggable Engine (CEL or expr).
package def

// Kind is the result kind a definition field expects from an expression.
type Kind int

const (
	AnyKind  Kind = iota // any value (attrs, keys, vars, template parts)
	BoolKind             // match / when
	ListKind             // for_each
)

func (k Kind) String() string {
	return [...]string{"any", "bool", "list"}[k]
}

// VarType is the declared static type of a variable visible to an expression.
type VarType int

const (
	Dyn       VarType = iota // decoded JSON (body, fan-out item)
	StringMap                // headers
	DynMap                   // vars, event
	String                   // source, path
)

// Decl declares one variable visible to an expression.
type Decl struct {
	Name string
	Type VarType
}

// Engine compiles expression source for a given scope.
type Engine interface {
	Name() string
	// Compile type-checks src against decls. want is the result kind the
	// field needs; engines reject statically-known mismatches.
	Compile(src string, decls []Decl, want Kind) (Program, error)
}

// Program is a compiled, goroutine-safe expression.
type Program interface {
	// Eval runs the program. Results are plain Go values: nil, bool, int64,
	// float64, string, []any, map[string]any.
	Eval(vars map[string]any) (any, error)
}

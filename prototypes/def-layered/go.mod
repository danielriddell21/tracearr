module github.com/danielriddell21/tracearr/prototypes/def-layered

go 1.27.1

require (
	github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0
	github.com/expr-lang/expr v1.18.1
	github.com/tetratelabs/wazero v1.12.0
	go.starlark.net v0.0.0-20261021141710-4f4267fb140d
	gopkg.in/yaml.v3 v3.0.1
)

require golang.org/x/sys v0.44.0 // indirect

replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures

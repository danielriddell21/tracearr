module github.com/danielriddell21/tracearr/prototypes/def-layered

go 1.27.1

require github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0

require (
	github.com/expr-lang/expr v1.18.1 // indirect
	github.com/tetratelabs/wazero v1.12.0 // indirect
	go.starlark.net v0.0.0-20261021141710-4f4267fb140d // indirect
	golang.org/x/sys v0.44.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures

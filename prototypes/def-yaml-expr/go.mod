module github.com/danielriddell21/tracearr/prototypes/def-yaml-expr

go 1.27.1

require github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0

require (
	cel.dev/cel-go v0.33.4 // indirect
	github.com/expr-lang/expr v1.18.1 // indirect
	go.yaml.in/yaml/v3 v3.0.4 // indirect
)

replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures

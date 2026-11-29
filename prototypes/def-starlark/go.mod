module github.com/danielriddell21/tracearr/prototypes/def-starlark

go 1.27.1

require (
	github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0-00010101000000-000000000000
	go.starlark.net v0.0.0-20261021141710-4f4267fb140d
)

require (
	golang.org/x/sys v0.47.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures

//go:build !cel && !expr && !hello

package main

import "github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/def"

type stub struct{}

func (stub) Name() string                                              { return "stub" }
func (stub) Compile(string, []def.Decl, def.Kind) (def.Program, error) { return prog{}, nil }

type prog struct{}

func (prog) Eval(map[string]any) (any, error) { return true, nil }

// baseline: yaml + def, no expression engine
func main() { run(stub{}) }

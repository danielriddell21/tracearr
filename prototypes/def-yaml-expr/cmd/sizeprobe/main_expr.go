//go:build expr && !cel

package main

import "github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/engines/expreng"

func main() { run(expreng.New()) }

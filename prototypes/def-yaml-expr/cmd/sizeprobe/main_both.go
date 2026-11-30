//go:build cel && expr

package main

import (
	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/engines/celeng"
	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/engines/expreng"
)

func main() { run(celeng.New()); run(expreng.New()) }

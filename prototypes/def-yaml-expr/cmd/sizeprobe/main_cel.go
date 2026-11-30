//go:build cel && !expr

package main

import "github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/engines/celeng"

func main() { run(celeng.New()) }

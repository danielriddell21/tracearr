package main

import (
	"fmt"

	"github.com/danielriddell21/tracearr/prototypes/def-yaml-expr/def"
)

const tiny = `apiVersion: tracearr.dev/v1alpha1
kind: Source
metadata: { name: t }
spec:
  ingress: { kind: webhook }
  events:
    - { match: "true", type: "t.{{ body.a }}", keys: { k: body.a } }
`

func run(eng def.Engine) {
	src, _, errs := def.LoadBytes("t.yaml", []byte(tiny), eng, func(string) string { return "" })
	if len(errs) > 0 {
		fmt.Println(errs)
		return
	}
	evs, err := src.Handle(def.Delivery{Kind: "webhook", Body: []byte(`{"a":"x"}`)})
	fmt.Println(evs, err)
}

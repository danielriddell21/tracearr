// Throwaway: smallest main that pulls in the engine, for binary-size measurement.
package main

import (
	"context"
	"fmt"

	defottl "github.com/danielriddell21/tracearr/prototypes/def-ottl"
	"github.com/danielriddell21/tracearr/prototypes/fixtures"
)

func main() {
	e, err := defottl.LoadDir("packs", defottl.Options{Experimental: true, Secrets: map[string]string{"script_token": "x"}})
	if err != nil {
		panic(err)
	}
	sc, _ := fixtures.Load("arr-movie-happy")
	ld, _ := defottl.FromFixture(sc.Events[0])
	evs, err := e.Process(context.Background(), ld)
	fmt.Println(len(evs), err)
}

// stubs serves fake SABnzbd / Sonarr / NZBGet that replay fixture h responses.
//
//	go run ./cmd/stubs -app sabnzbd -listen :8080
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"github.com/danielriddell21/tracearr/prototypes/netcap"
)

func main() {
	app := flag.String("app", "sabnzbd", "sabnzbd | sonarr | nzbget")
	listen := flag.String("listen", ":8080", "listen address")
	flag.Parse()
	sc, err := fixtures.Load("network-arr-grab")
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("stub %s on %s", *app, *listen)
	log.Fatal(http.ListenAndServe(*listen, netcap.NewStub(*app, sc)))
}

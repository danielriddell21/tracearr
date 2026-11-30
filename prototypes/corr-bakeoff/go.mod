module github.com/danielriddell21/tracearr/prototypes/corr-bakeoff

go 1.27.1

require (
	github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0
	go.etcd.io/bbolt v1.5.0
	gopkg.in/yaml.v3 v3.0.1
)

require golang.org/x/sys v0.45.0 // indirect

replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures

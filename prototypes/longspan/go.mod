module github.com/danielriddell21/tracearr/prototypes/longspan

go 1.27.1

require (
	github.com/danielriddell21/tracearr/prototypes/fixtures v0.0.0
	go.opentelemetry.io/otel v1.46.0
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp v1.46.0
	go.opentelemetry.io/otel/sdk v1.46.0
	go.opentelemetry.io/otel/trace v1.46.0
)

replace github.com/danielriddell21/tracearr/prototypes/fixtures => ../fixtures

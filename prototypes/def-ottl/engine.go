package defottl

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danielriddell21/tracearr/prototypes/fixtures"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottllog"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/ottlfuncs"
	xottlfuncs "github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/xottl/ottlfuncs"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"gopkg.in/yaml.v3"
)

// Pack is one source definition file (packs/*.yaml).
//
// The shape deliberately mirrors the Collector: `auth`/`drop` are lists of
// OTTL conditions (filterprocessor semantics), `log_statements` is the
// transformprocessor "advanced" shape (groups with optional conditions).
type Pack struct {
	Source string   `yaml:"source"`
	Paths  []string `yaml:"paths"` // receiver paths (webhook/script) and polled URL paths
	// Auth: ALL conditions must be true, else the delivery is rejected. Evaluated
	// before any statement, on the raw body and headers.
	Auth []string `yaml:"auth"`
	// LogStatements run in order on one TransformContext with one shared cache.
	LogStatements []Group `yaml:"log_statements"`
	// Drop: if ANY is true after the statements, the delivery yields no Event.
	Drop []string `yaml:"drop"`
}

type Group struct {
	Conditions []string `yaml:"conditions"`
	Statements []string `yaml:"statements"`
}

type compiledGroup struct {
	conds []*ottl.Condition[tctx]
	stmts []*ottl.Statement[tctx]
}

type compiledPack struct {
	Pack
	auth   []*ottl.Condition[tctx]
	groups []compiledGroup
	drop   []*ottl.Condition[tctx]
	loc    int // statement+condition count, for the scorecard
}

// Options configure the engine.
type Options struct {
	// Experimental enables the alpha feature gates ottl.functions.enableLambda
	// and pkg.ottl.functions.enableExperimental, and registers xottl's
	// experimental converters (MapEach, Filter, ...). Packs that use MapEach
	// fail to load without it.
	Experimental bool
	// Secrets resolved by Secret("name").
	Secrets map[string]string
}

type Engine struct {
	packs map[string]*compiledPack // by source name
	opts  Options
}

// ErrUnauthorized is returned per delivery when the auth conditions fail.
var ErrUnauthorized = errors.New("unauthorized")

// Functions returns the function map used by every pack: OTTL standard
// functions, optionally the experimental ones, plus our four custom ones.
func Functions(opts Options) map[string]ottl.Factory[tctx] {
	fs := ottlfuncs.StandardFuncs[tctx]()
	if opts.Experimental {
		fs = xottlfuncs.WithExperimentalConverters(fs)
	}
	for _, f := range []ottl.Factory[tctx]{
		newSecureEqualsFactory(), newVerifyHMACFactory(), newSecretFactory(opts.Secrets), newExplodeFactory(),
	} {
		fs[f.Name()] = f
	}
	return fs
}

func setGates(on bool) error {
	for _, id := range []string{"ottl.functions.enableLambda", "pkg.ottl.functions.enableExperimental"} {
		if err := featuregate.GlobalRegistry().Set(id, on); err != nil {
			return err
		}
	}
	return nil
}

// LoadDir loads every *.yaml in dir.
func LoadDir(dir string, opts Options) (*Engine, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	sort.Strings(files)
	var packs []Pack
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var p Pack
		if err := yaml.Unmarshal(b, &p); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		packs = append(packs, p)
	}
	return New(packs, opts)
}

// New compiles packs. Parse/type errors are returned here (load time).
func New(packs []Pack, opts Options) (*Engine, error) {
	if err := setGates(opts.Experimental); err != nil {
		return nil, err
	}
	parser, err := ottllog.NewParser(Functions(opts), componenttest.NewNopTelemetrySettings(), ottllog.EnablePathContextNames())
	if err != nil {
		return nil, err
	}
	e := &Engine{packs: map[string]*compiledPack{}, opts: opts}
	for _, p := range packs {
		cp := &compiledPack{Pack: p}
		if cp.auth, err = parser.ParseConditions(p.Auth); err != nil {
			return nil, fmt.Errorf("pack %s auth: %w", p.Source, err)
		}
		if cp.drop, err = parser.ParseConditions(p.Drop); err != nil {
			return nil, fmt.Errorf("pack %s drop: %w", p.Source, err)
		}
		cp.loc = len(p.Auth) + len(p.Drop)
		for i, g := range p.LogStatements {
			var cg compiledGroup
			if cg.conds, err = parser.ParseConditions(g.Conditions); err != nil {
				return nil, fmt.Errorf("pack %s group %d conditions: %w", p.Source, i, err)
			}
			if cg.stmts, err = parser.ParseStatements(g.Statements); err != nil {
				return nil, fmt.Errorf("pack %s group %d: %w", p.Source, i, err)
			}
			cp.loc += len(g.Conditions) + len(g.Statements)
			cp.groups = append(cp.groups, cg)
		}
		e.packs[p.Source] = cp
	}
	return e, nil
}

// StatementCount returns the number of OTTL statements+conditions per source.
func (e *Engine) StatementCount() map[string]int {
	out := map[string]int{}
	for k, p := range e.packs {
		out[k] = p.loc
	}
	return out
}

// Process runs the matching pack over every log record and returns the
// Events. Records appended during processing (Explode) are processed too,
// because the loop re-reads Len().
func (e *Engine) Process(ctx context.Context, ld plog.Logs) ([]fixtures.Event, error) {
	var out []fixtures.Event
	var errs []error
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		rl := ld.ResourceLogs().At(i)
		src, _ := rl.Resource().Attributes().Get(resSource)
		p := e.packs[src.Str()]
		if p == nil {
			errs = append(errs, fmt.Errorf("no pack for source %q", src.Str()))
			continue
		}
		for j := 0; j < rl.ScopeLogs().Len(); j++ {
			sl := rl.ScopeLogs().At(j)
			for k := 0; k < sl.LogRecords().Len(); k++ {
				ev, keep, err := e.processOne(ctx, p, rl, sl, sl.LogRecords().At(k))
				if err != nil {
					errs = append(errs, err)
					continue
				}
				if keep {
					out = append(out, ev)
				}
			}
		}
	}
	return out, errors.Join(errs...)
}

func (e *Engine) processOne(ctx context.Context, p *compiledPack, rl plog.ResourceLogs, sl plog.ScopeLogs, lr plog.LogRecord) (fixtures.Event, bool, error) {
	cache := pcommon.NewMap()
	t := ottllog.NewTransformContext(rl, sl, lr, ottllog.WithCache(&cache))
	defer t.Close()
	for _, c := range p.auth {
		ok, err := c.Eval(ctx, t)
		if err != nil || !ok {
			return fixtures.Event{}, false, fmt.Errorf("%s: %w (condition %q, err=%v)", p.Source, ErrUnauthorized, redact(c.String()), err)
		}
	}
	for _, g := range p.groups {
		run := len(g.conds) == 0
		for _, c := range g.conds {
			ok, err := c.Eval(ctx, t)
			if err != nil {
				return fixtures.Event{}, false, fmt.Errorf("%s: group condition %q: %w", p.Source, c.String(), err)
			}
			if ok {
				run = true
				break
			}
		}
		if !run {
			continue
		}
		for _, s := range g.stmts {
			if _, _, err := s.Execute(ctx, t); err != nil {
				return fixtures.Event{}, false, fmt.Errorf("%s: statement %q: %w", p.Source, s.String(), err)
			}
		}
	}
	for _, c := range p.drop {
		ok, err := c.Eval(ctx, t)
		if err != nil {
			return fixtures.Event{}, false, fmt.Errorf("%s: drop condition %q: %w", p.Source, c.String(), err)
		}
		if ok {
			return fixtures.Event{}, false, nil
		}
	}
	return toEvent(p.Source, lr)
}

// redact keeps auth condition text out of error output (it may embed a
// literal secret if the pack author did not use Secret()).
func redact(s string) string {
	if len(s) > 24 {
		return s[:24] + "…"
	}
	return s
}

// toEvent maps the log record onto the contract:
//
//	log.event_name                    -> Type ("" = unclassified -> no Event)
//	log.time                          -> Time
//	attributes["tracearr.id"]         -> ID
//	attributes["tracearr.key.<name>"] -> Keys (string, number, or slice = repeated key)
//	any other attribute, except header.* and tracearr.* -> Attrs
func toEvent(source string, lr plog.LogRecord) (fixtures.Event, bool, error) {
	if lr.EventName() == "" {
		return fixtures.Event{}, false, nil
	}
	ev := fixtures.Event{
		Source: source,
		Type:   lr.EventName(),
		Time:   lr.Timestamp().AsTime().UTC(),
		Attrs:  map[string]any{},
		Raw:    []byte(lr.Body().AsString()),
	}
	if ev.Time.Equal(time.Unix(0, 0).UTC()) {
		ev.Time = lr.ObservedTimestamp().AsTime().UTC()
	}
	var keyNames []string
	keyVals := map[string]pcommon.Value{}
	lr.Attributes().Range(func(k string, v pcommon.Value) bool {
		switch {
		case k == "tracearr.id":
			ev.ID = v.AsString()
		case strings.HasPrefix(k, "tracearr.key."):
			keyNames = append(keyNames, strings.TrimPrefix(k, "tracearr.key."))
			keyVals[strings.TrimPrefix(k, "tracearr.key.")] = v
		case strings.HasPrefix(k, "header."), strings.HasPrefix(k, "tracearr."):
			// ingress or internal scratch: never exported
		default:
			if a, ok := attrValue(v); ok {
				ev.Attrs[k] = a
			}
		}
		return true
	})
	sort.Strings(keyNames)
	for _, n := range keyNames {
		v := keyVals[n]
		if v.Type() == pcommon.ValueTypeSlice {
			for i := 0; i < v.Slice().Len(); i++ {
				if s := scalarString(v.Slice().At(i)); s != "" {
					ev.Keys = append(ev.Keys, fixtures.Key{Name: n, Value: s})
				}
			}
		} else if s := scalarString(v); s != "" {
			ev.Keys = append(ev.Keys, fixtures.Key{Name: n, Value: s})
		}
	}
	return ev, true, nil
}

func scalarString(v pcommon.Value) string {
	if v.Type() == pcommon.ValueTypeDouble && v.Double() == math.Trunc(v.Double()) {
		return strconv.FormatInt(int64(v.Double()), 10)
	}
	if v.Type() == pcommon.ValueTypeEmpty {
		return ""
	}
	return v.AsString()
}

func attrValue(v pcommon.Value) (any, bool) {
	switch v.Type() {
	case pcommon.ValueTypeStr:
		return v.Str(), true
	case pcommon.ValueTypeInt:
		return v.Int(), true
	case pcommon.ValueTypeDouble:
		return v.Double(), true
	case pcommon.ValueTypeBool:
		return v.Bool(), true
	case pcommon.ValueTypeSlice:
		out := make([]string, 0, v.Slice().Len())
		for i := 0; i < v.Slice().Len(); i++ {
			out = append(out, scalarString(v.Slice().At(i)))
		}
		return out, true
	default: // maps, bytes, empty: not span-attribute material
		return nil, false
	}
}

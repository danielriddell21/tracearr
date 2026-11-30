package def

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// compiled forms

type cExpr struct {
	src  Expr
	prog Program
}

type cTemplate struct {
	lits  []string // len(lits) == len(parts)+1
	parts []cExpr
}

type cValue struct {
	name string
	typ  string
	e    cExpr
}

type cRule struct {
	name    string
	match   cExpr
	drop    bool
	forEach *cExpr
	as      string
	typ     cTemplate
	id      cTemplate
	keys    []cValue
	attrs   []cValue
}

// Source is one compiled source definition.
type Source struct {
	Name    string
	File    string
	Ingress Ingress
	auth    verifier
	vars    []cValue
	rules   []cRule
}

// Model is one compiled TraceModel (sanity emitter only).
type Model struct {
	Name         string
	JoinKeys     []string
	Links        []LinkRule
	Fallback     cTemplate
	FallbackKind string
	Spans        []cSpanRule
}

type cSpanRule struct {
	When cExpr
	Name cTemplate
	Kind string
	Root bool
}

// LoadError collects every problem in a definition directory, each with a
// file:line:col prefix, so users fix them in one pass.
type LoadError struct{ Errs []error }

func (e *LoadError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d definition error(s):", len(e.Errs))
	for _, x := range e.Errs {
		b.WriteString("\n  ")
		b.WriteString(strings.ReplaceAll(x.Error(), "\n", "\n    "))
	}
	return b.String()
}

type compiler struct {
	eng  Engine
	file string
	errs []error
}

func (c *compiler) fail(line, col int, path string, err error) {
	c.errs = append(c.errs, fmt.Errorf("%s:%d:%d: %s: %v", c.file, line, col, path, err))
}

func (c *compiler) expr(e Expr, path string, decls []Decl, want Kind) cExpr {
	if e.Src == "" {
		c.fail(e.Line, e.Col, path, errors.New("empty expression"))
		return cExpr{src: e}
	}
	p, err := c.eng.Compile(e.Src, decls, want)
	if err != nil {
		c.fail(e.Line, e.Col, path, err)
	}
	return cExpr{src: e, prog: p}
}

func (c *compiler) template(t Template, path string, decls []Decl) cTemplate {
	var out cTemplate
	s := t.Src
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			out.lits = append(out.lits, s)
			return out
		}
		j := strings.Index(s[i:], "}}")
		if j < 0 {
			c.fail(t.Line, t.Col, path, fmt.Errorf("unterminated {{ in template %q", t.Src))
			out.lits = append(out.lits, s)
			return out
		}
		out.lits = append(out.lits, s[:i])
		inner := strings.TrimSpace(s[i+2 : i+j])
		out.parts = append(out.parts, c.expr(Expr{inner, t.Line, t.Col}, path+" {{"+inner+"}}", decls, AnyKind))
		s = s[i+j+2:]
	}
}

var sourceDecls = []Decl{{"body", Dyn}, {"headers", StringMap}, {"source", String}, {"path", String}}

func (c *compiler) values(m OrderedMap, path string, decls []Decl) []cValue {
	var out []cValue
	for _, e := range m {
		out = append(out, cValue{name: e.Name, typ: e.Type, e: c.expr(e.Expr, fmt.Sprintf("%s[%q]", path, e.Name), decls, AnyKind)})
	}
	return out
}

func (c *compiler) source(d SourceDoc, secret func(string) string) *Source {
	s := &Source{Name: d.Metadata.Name, File: c.file, Ingress: d.Spec.Ingress}
	if s.Name == "" {
		c.fail(1, 1, "metadata.name", errors.New("required"))
	}
	switch d.Spec.Ingress.Kind {
	case "webhook", "script", "poll":
	default:
		c.fail(1, 1, "spec.ingress.kind", fmt.Errorf("%q is not one of webhook, script, poll", d.Spec.Ingress.Kind))
	}
	if d.Spec.Ingress.Path == "" {
		s.Ingress.Path = "/" + d.Spec.Ingress.Kind + "/" + s.Name
	}
	if s.Ingress.MaxBody == 0 {
		s.Ingress.MaxBody = 1 << 20
	}
	if d.Spec.Decode != "" && d.Spec.Decode != "json" {
		c.fail(1, 1, "spec.decode", fmt.Errorf("%q: only json is implemented", d.Spec.Decode))
	}
	v, err := buildAuth(d.Spec.Auth, secret)
	if err != nil {
		c.fail(1, 1, "spec.auth", err)
	}
	s.auth = v

	decls := append([]Decl{}, sourceDecls...)
	decls = append(decls, Decl{"vars", DynMap})
	s.vars = c.values(d.Spec.Vars, "spec.vars", decls)
	if len(d.Spec.Events) == 0 {
		c.fail(1, 1, "spec.events", errors.New("at least one rule is required"))
	}
	for i, r := range d.Spec.Events {
		name := r.Name
		if name == "" {
			name = fmt.Sprint(i)
		}
		p := fmt.Sprintf("spec.events[%s]", name)
		cr := cRule{name: name, drop: r.Drop}
		cr.match = c.expr(r.Match, p+".match", decls, BoolKind)
		if r.Drop {
			if !r.Type.Empty() || len(r.Attrs) > 0 || len(r.Keys) > 0 {
				c.fail(r.Match.Line, r.Match.Col, p, errors.New("drop: true rule must not set type, keys or attrs"))
			}
			s.rules = append(s.rules, cr)
			continue
		}
		rd := decls
		if !r.ForEach.Empty() {
			fe := c.expr(r.ForEach, p+".for_each", decls, ListKind)
			cr.forEach = &fe
			cr.as = or(r.As, "item")
			rd = append(append([]Decl{}, decls...), Decl{cr.as, Dyn})
		} else if r.As != "" {
			c.fail(r.Match.Line, r.Match.Col, p+".as", errors.New("as: needs for_each"))
		}
		if r.Type.Empty() {
			c.fail(r.Match.Line, r.Match.Col, p+".type", errors.New("required"))
		}
		cr.typ = c.template(r.Type, p+".type", rd)
		cr.id = c.template(r.ID, p+".id", rd)
		cr.keys = c.values(r.Keys, p+".keys", rd)
		cr.attrs = c.values(r.Attrs, p+".attrs", rd)
		for _, a := range r.Attrs {
			switch a.Type {
			case "", "auto", "string", "int", "bool":
			default:
				c.fail(a.Line, a.Col, fmt.Sprintf("%s.attrs[%q].type", p, a.Name), fmt.Errorf("%q is not one of string, int, bool", a.Type))
			}
		}
		s.rules = append(s.rules, cr)
	}
	return s
}

var modelDecls = []Decl{{"event", DynMap}}

func (c *compiler) model(d ModelDoc) *Model {
	m := &Model{Name: d.Metadata.Name, JoinKeys: d.Spec.JoinKeys, Links: d.Spec.Links}
	if len(m.JoinKeys) == 0 {
		c.fail(1, 1, "spec.join_keys", errors.New("at least one join key is required"))
	}
	m.FallbackKind = d.Spec.Fallback.Kind
	m.Fallback = c.template(d.Spec.Fallback.Name, "spec.root_fallback.name", modelDecls)
	for i, sr := range d.Spec.Spans {
		p := fmt.Sprintf("spec.spans[%d]", i)
		m.Spans = append(m.Spans, cSpanRule{c.expr(sr.When, p+".when", modelDecls, BoolKind), c.template(sr.Name, p+".name", modelDecls), sr.Kind, sr.Root})
	}
	return m
}

// Set is everything loaded from one directory.
type Set struct {
	Engine  Engine
	Sources []*Source
	Models  []*Model
}

// LoadDir reads every *.yaml file (one document per file) in dir.
func LoadDir(dir string, eng Engine, secret func(string) string) (*Set, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("%s: no *.yaml files", dir)
	}
	set := &Set{Engine: eng}
	var errs []error
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		src, mod, ferrs := LoadBytes(filepath.Base(f), raw, eng, secret)
		errs = append(errs, ferrs...)
		if src != nil {
			set.Sources = append(set.Sources, src)
		}
		if mod != nil {
			set.Models = append(set.Models, mod)
		}
	}
	seen := map[string]string{}
	for _, s := range set.Sources {
		k := s.Ingress.Kind + " " + s.Ingress.Path
		if prev, dup := seen[k]; dup {
			errs = append(errs, fmt.Errorf("%s: ingress %s already used by %s", s.File, k, prev))
		}
		seen[k] = s.File
	}
	if len(errs) > 0 {
		return nil, &LoadError{errs}
	}
	return set, nil
}

// LoadBytes parses and compiles one YAML document.
func LoadBytes(name string, raw []byte, eng Engine, secret func(string) string) (*Source, *Model, []error) {
	var h Header
	if err := yaml.Unmarshal(raw, &h); err != nil {
		return nil, nil, []error{fmt.Errorf("%s: %v", name, err)}
	}
	strict := yaml.NewDecoder(bytes.NewReader(raw))
	strict.KnownFields(true)
	c := &compiler{eng: eng, file: name}
	if h.APIVersion != "tracearr.dev/v1alpha1" {
		c.fail(1, 1, "apiVersion", fmt.Errorf("%q is not tracearr.dev/v1alpha1", h.APIVersion))
	}
	switch h.Kind {
	case "Source":
		var d SourceDoc
		if err := strict.Decode(&d); err != nil {
			return nil, nil, []error{fmt.Errorf("%s: %v", name, err)}
		}
		s := c.source(d, secret)
		if len(c.errs) > 0 {
			return nil, nil, c.errs
		}
		return s, nil, nil
	case "TraceModel":
		var d ModelDoc
		if err := strict.Decode(&d); err != nil {
			return nil, nil, []error{fmt.Errorf("%s: %v", name, err)}
		}
		m := c.model(d)
		if len(c.errs) > 0 {
			return nil, nil, c.errs
		}
		return nil, m, nil
	}
	return nil, nil, []error{fmt.Errorf("%s: kind %q is not one of Source, TraceModel", name, h.Kind)}
}

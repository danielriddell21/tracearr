package def

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// Expr is one expression leaf, with its YAML position for error messages.
type Expr struct {
	Src       string
	Line, Col int
}

func (e *Expr) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected an expression string", n.Line)
	}
	e.Src, e.Line, e.Col = n.Value, n.Line, n.Column
	return nil
}

func (e Expr) Empty() bool { return e.Src == "" }

// Template is a literal string with {{ expr }} holes, e.g. "radarr:grab:{{ body.downloadId }}".
type Template struct{ Expr }

// Value is an attr/key/var entry: either a bare expression or {expr, type}.
type Value struct {
	Expr
	Type string
}

// Entry is one ordered name → Value pair.
type Entry struct {
	Name string
	Value
}

// OrderedMap keeps YAML key order (vars depend on earlier vars) and
// supports YAML anchors and `<<: *merge`.
type OrderedMap []Entry

func (m *OrderedMap) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a mapping of name: expression", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Value == "<<" {
			var base OrderedMap
			if err := base.UnmarshalYAML(v); err != nil {
				return err
			}
			*m = append(*m, base...)
			continue
		}
		var val Value
		if v.Kind == yaml.AliasNode {
			v = v.Alias
		}
		switch v.Kind {
		case yaml.ScalarNode:
			val.Expr = Expr{v.Value, v.Line, v.Column}
		case yaml.MappingNode:
			for j := 0; j+1 < len(v.Content); j += 2 {
				kk, vv := v.Content[j], v.Content[j+1]
				switch kk.Value {
				case "expr":
					val.Expr = Expr{vv.Value, vv.Line, vv.Column}
				case "type":
					val.Type = vv.Value
				default:
					return fmt.Errorf("line %d: %s: unknown field %q (want expr, type)", kk.Line, k.Value, kk.Value)
				}
			}
			if val.Src == "" {
				return fmt.Errorf("line %d: %s: missing expr", v.Line, k.Value)
			}
		default:
			return fmt.Errorf("line %d: %s: expected expression or {expr, type}", v.Line, k.Value)
		}
		// later entries override earlier ones with the same name (merge semantics)
		replaced := false
		for idx := range *m {
			if (*m)[idx].Name == k.Value {
				(*m)[idx].Value, replaced = val, true
			}
		}
		if !replaced {
			*m = append(*m, Entry{k.Value, val})
		}
	}
	return nil
}

// StringList accepts a scalar or a list.
type StringList []string

func (s *StringList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*s = []string{n.Value}
		return nil
	}
	var l []string
	if err := n.Decode(&l); err != nil {
		return err
	}
	*s = l
	return nil
}

type Header struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
}

type SourceDoc struct {
	Header `yaml:",inline"`
	Spec   SourceSpec `yaml:"spec"`
}

type SourceSpec struct {
	Ingress Ingress    `yaml:"ingress"`
	Auth    AuthSpec   `yaml:"auth"`
	Decode  string     `yaml:"decode"`
	Vars    OrderedMap `yaml:"vars"`
	Events  []Rule     `yaml:"events"`
}

type Ingress struct {
	Kind    string `yaml:"kind"` // webhook | script | poll
	Path    string `yaml:"path"` // exact path; for poll a "METHOD URL" prefix
	MaxBody int    `yaml:"max_body"`
}

type AuthSpec struct {
	Preset          string     `yaml:"preset"` // none | bearer | basic | hmac | standard-webhooks
	Header          string     `yaml:"header"`
	Prefix          *string    `yaml:"prefix"`
	Algorithm       string     `yaml:"algorithm"`
	Encoding        string     `yaml:"encoding"`
	SignedContent   string     `yaml:"signed_content"`
	TimestampHeader string     `yaml:"timestamp_header"`
	IDHeader        string     `yaml:"id_header"`
	Tolerance       string     `yaml:"tolerance"`
	Separator       string     `yaml:"separator"`
	SecretEnv       StringList `yaml:"secret_env"`
	SecretEncoding  string     `yaml:"secret_encoding"` // raw | base64 | whsec
	UsernameEnv     string     `yaml:"username_env"`
	PasswordEnv     string     `yaml:"password_env"`
	WhenSecretEmpty string     `yaml:"when_secret_empty"` // reject (default) | skip
}

type Rule struct {
	Name    string     `yaml:"name"`
	Match   Expr       `yaml:"match"`
	Drop    bool       `yaml:"drop"`
	ForEach Expr       `yaml:"for_each"`
	As      string     `yaml:"as"`
	Type    Template   `yaml:"type"`
	ID      Template   `yaml:"id"`
	Keys    OrderedMap `yaml:"keys"`
	Attrs   OrderedMap `yaml:"attrs"`
}

type ModelDoc struct {
	Header `yaml:",inline"`
	Spec   ModelSpec `yaml:"spec"`
}

// ModelSpec is a deliberately tiny trace model used only by the sanity
// key-join emitter (def/sanity.go): join keys, link keys, and span-naming
// expressions. It is NOT a correlation model (no state, no lifecycle).
type ModelSpec struct {
	JoinKeys []string   `yaml:"join_keys"` // events sharing a value of any of these keys form one trace
	Links    []LinkRule `yaml:"links"`     // cross-trace links
	Fallback struct {
		Name Template `yaml:"name"`
		Kind string   `yaml:"kind"`
	} `yaml:"root_fallback"` // synthetic root name when the first event is not a root rule
	Spans []SpanRule `yaml:"spans"`
}

// LinkRule: a trace whose events carry key From=v links to the trace whose events carry key To=v.
type LinkRule struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

type SpanRule struct {
	When Expr     `yaml:"when"`
	Name Template `yaml:"name"`
	Kind string   `yaml:"kind"`
	Root bool     `yaml:"root"` // when matched by the trace's first event, this span is the trace root
}

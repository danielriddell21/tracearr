package def

import (
	"fmt"
	"math"
	"strconv"
)

// Str is the host-provided `str()` function (registered in both engines):
// the contract's id normalisation. Integral JSON numbers become decimal
// strings, nil becomes "".
func Str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e18 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case uint64:
		return strconv.FormatUint(x, 10)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

// normAttr converts an expression result into a contract attribute value
// (string, bool, int64, float64, []string). ok=false means "omit".
func normAttr(v any, typ string) (any, bool, error) {
	if v == nil {
		return nil, false, nil
	}
	if s, isStr := v.(string); isStr && s == "" {
		return nil, false, nil
	}
	switch typ {
	case "", "auto":
	case "string":
		return Str(v), true, nil
	case "int":
		switch x := v.(type) {
		case string:
			n, err := strconv.ParseInt(x, 10, 64)
			if err != nil {
				return nil, false, fmt.Errorf("type int: cannot convert %q", x)
			}
			return n, true, nil
		case float64:
			return int64(x), true, nil
		case int64:
			return x, true, nil
		}
		return nil, false, fmt.Errorf("type int: cannot convert %T", v)
	case "bool":
		if b, ok := v.(bool); ok {
			return b, true, nil
		}
		return nil, false, fmt.Errorf("type bool: got %T", v)
	default:
		return nil, false, fmt.Errorf("unknown attr type %q", typ)
	}
	switch x := v.(type) {
	case string, bool, int64:
		return x, true, nil
	case int:
		return int64(x), true, nil
	case uint64:
		return int64(x), true, nil
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e18 {
			return int64(x), true, nil
		}
		return x, true, nil
	case []any:
		if len(x) == 0 {
			return nil, false, nil
		}
		out := make([]string, 0, len(x))
		for _, e := range x {
			out = append(out, Str(e))
		}
		return out, true, nil
	case []string:
		if len(x) == 0 {
			return nil, false, nil
		}
		return x, true, nil
	default:
		return nil, false, fmt.Errorf("attribute value must be scalar or list, got %T", v)
	}
}

// normKeys converts a key expression result into 0..N key values.
func normKeys(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		var out []string
		for _, e := range x {
			if s := Str(e); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return x
	default:
		if s := Str(x); s != "" {
			return []string{s}
		}
		return nil
	}
}

// Fmt is the host-provided `fmt(format, [args])` (registered in both engines;
// CEL's own format() has no %02d, expr has no printf). Integral floats (every
// JSON number) are passed to Sprintf as int64 so %d works.
func Fmt(format string, args []any) string {
	a := make([]any, len(args))
	for i, v := range args {
		if f, ok := v.(float64); ok && f == math.Trunc(f) && math.Abs(f) < 1e18 {
			v = int64(f)
		}
		a[i] = v
	}
	return fmt.Sprintf(format, a...)
}

//go:build nostarlark

package deflayered

import "fmt"

type starlarkHook struct{}

func newStarlarkHook(rs RuleSpec, dir string) (*starlarkHook, error) {
	return nil, fmt.Errorf("built without Starlark support (nostarlark)")
}

func (h *starlarkHook) call(env map[string]any, d *Delivery, lim Limits) ([]rawEvent, error) {
	return nil, nil
}

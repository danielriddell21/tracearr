//go:build nowasm

package deflayered

import "fmt"

func newWasmAuth(path, secret string, lim Limits, reuse bool) (authenticator, error) {
	return nil, fmt.Errorf("built without WASM support (nowasm)")
}

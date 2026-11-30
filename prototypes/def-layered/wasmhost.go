//go:build !nowasm

package deflayered

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// Layer 3: WASM via wazero (pure Go, no CGO). Hand-rolled ABI (see plugins/ghsig):
// alloc(n)->ptr, verify(ptr,len)->(ptr<<32|len). WASI is instantiated with no FS, no env,
// no args, no network, deterministic clock/rand (wazero defaults).
// Limits: memory pages (hard), wall-clock via context (CloseOnContextDone).

type WasmModule struct {
	rt       wazero.Runtime
	compiled wazero.CompiledModule
	timeout  time.Duration

	reuse bool
	mu    sync.Mutex
	warm  api.Module
}

const defaultWasmMemMB = 64

var (
	cacheOnce sync.Once
	cache     wazero.CompilationCache
)

// compileCache: in-memory, or on disk when DEFL_WASM_CACHE is set (survives process restarts).
// Compiling the 4.7 MB Go-built plugin costs ~1.3 s cold.
func compileCache() wazero.CompilationCache {
	cacheOnce.Do(func() {
		if dir := os.Getenv("DEFL_WASM_CACHE"); dir != "" {
			if c, err := wazero.NewCompilationCacheWithDir(dir); err == nil {
				cache = c
				return
			}
		}
		cache = wazero.NewCompilationCache()
	})
	return cache
}

func LoadWasm(path string, lim Limits, reuse bool) (*WasmModule, error) {
	bin, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	mem := lim.MemoryMB
	if mem == 0 {
		mem = defaultWasmMemMB
	}
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().
		WithCompilationCache(compileCache()).
		WithMemoryLimitPages(mem*16). // 64 KiB pages
		WithCloseOnContextDone(true))
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	cm, err := rt.CompileModule(ctx, bin)
	if err != nil {
		rt.Close(ctx)
		return nil, err
	}
	to := lim.Timeout
	if to == 0 {
		to = 250 * time.Millisecond
	}
	return &WasmModule{rt: rt, compiled: cm, timeout: to, reuse: reuse}, nil
}

func (w *WasmModule) instantiate(ctx context.Context) (api.Module, error) {
	m, err := w.rt.InstantiateModule(ctx, w.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		return nil, err
	}
	if init := m.ExportedFunction("_initialize"); init != nil { // Go/TinyGo reactor init
		if _, err := init.Call(ctx); err != nil {
			m.Close(ctx)
			return nil, fmt.Errorf("_initialize: %w", err)
		}
	}
	return m, nil
}

// Call runs export(fn) with a JSON input and returns its JSON output.
func (w *WasmModule) Call(fn string, in []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
	defer cancel()
	var m api.Module
	var err error
	if w.reuse {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.warm == nil || w.warm.IsClosed() {
			if w.warm, err = w.instantiate(ctx); err != nil {
				return nil, err
			}
		}
		m = w.warm
	} else {
		if m, err = w.instantiate(ctx); err != nil {
			return nil, err
		}
		defer m.Close(context.Background())
	}
	res, err := m.ExportedFunction("alloc").Call(ctx, uint64(len(in)))
	if err != nil {
		return nil, fmt.Errorf("alloc: %w", err)
	}
	p := uint32(res[0])
	if !m.Memory().Write(p, in) {
		return nil, fmt.Errorf("write out of range")
	}
	res, err = m.ExportedFunction(fn).Call(ctx, uint64(p), uint64(len(in)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fn, err)
	}
	if f := m.ExportedFunction("free"); f != nil {
		f.Call(ctx, uint64(p))
	}
	op, ol := uint32(res[0]>>32), uint32(res[0])
	out, ok := m.Memory().Read(op, ol)
	if !ok {
		return nil, fmt.Errorf("read out of range")
	}
	cp := append([]byte(nil), out...)
	if f := m.ExportedFunction("free"); f != nil {
		f.Call(ctx, uint64(op))
	}
	return cp, nil
}

// CallRaw calls a no-result export with u32 args (used by the sandbox tests: spin, hog).
func (w *WasmModule) CallRaw(fn string, args ...uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
	defer cancel()
	m, err := w.instantiate(ctx)
	if err != nil {
		return err
	}
	defer m.Close(context.Background())
	_, err = m.ExportedFunction(fn).Call(ctx, args...)
	return err
}

type wasmAuth struct {
	mod    *WasmModule
	secret string
}

func newWasmAuth(path, secret string, lim Limits, reuse bool) (authenticator, error) {
	m, err := LoadWasm(path, lim, reuse)
	if err != nil {
		return nil, err
	}
	return &wasmAuth{m, secret}, nil
}

func (a *wasmAuth) verify(d *Delivery) error {
	in, _ := json.Marshal(map[string]any{"secret": a.secret, "headers": d.Headers, "body": d.Body})
	out, err := a.mod.Call("verify", in)
	if err != nil {
		return fmt.Errorf("wasm: %w", err)
	}
	var r struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return fmt.Errorf("wasm output: %w", err)
	}
	if !r.OK {
		return fmt.Errorf("%s", r.Reason)
	}
	return nil
}

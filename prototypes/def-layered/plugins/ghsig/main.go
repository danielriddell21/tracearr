//go:build wasip1

// ghsig is the WASM escape-hatch plugin: it verifies GitHub's dual webhook
// signature (X-Hub-Signature-256 required, legacy X-Hub-Signature sha1
// checked when present) over the exact wire bytes, in constant time.
//
// ABI (tiny, hand-rolled; no Extism):
//
//	alloc(n u32) -> ptr u32            host writes input JSON there
//	verify(ptr,len u32) -> u64         returns (outPtr<<32 | outLen); output JSON {"ok":bool,"reason":string}
//	spin(), hog(mb u32)                misbehaving exports, used only by the sandbox tests
//
// Build: GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o ghsig.wasm ./plugins/ghsig
package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"strings"
	"unsafe"
)

type input struct {
	Secret  string            `json:"secret"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"` // base64 in JSON
}

type output struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

var pinned = map[uint32][]byte{} // keep host-visible buffers alive

//go:wasmexport alloc
func alloc(n uint32) uint32 {
	b := make([]byte, n)
	p := uint32(uintptr(unsafe.Pointer(unsafe.SliceData(b))))
	pinned[p] = b
	return p
}

//go:wasmexport free
func free(p uint32) { delete(pinned, p) }

func header(h map[string]string, name string) (string, bool) {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

func check(sig, prefix string, mk func() hash.Hash, secret string, body []byte) bool {
	if !strings.HasPrefix(sig, prefix) {
		return false
	}
	got, err := hex.DecodeString(sig[len(prefix):])
	if err != nil {
		return false
	}
	m := hmac.New(mk, []byte(secret))
	m.Write(body)
	return hmac.Equal(got, m.Sum(nil))
}

func run(in input) output {
	if in.Secret == "" {
		return output{false, "no secret configured"}
	}
	s256, ok := header(in.Headers, "X-Hub-Signature-256")
	if !ok {
		return output{false, "missing X-Hub-Signature-256"}
	}
	if !check(s256, "sha256=", sha256.New, in.Secret, in.Body) {
		return output{false, "X-Hub-Signature-256 mismatch"}
	}
	if s1, ok := header(in.Headers, "X-Hub-Signature"); ok {
		if !check(s1, "sha1=", sha1.New, in.Secret, in.Body) {
			return output{false, "X-Hub-Signature (sha1) mismatch"}
		}
	}
	return output{OK: true}
}

//go:wasmexport verify
func verify(p, n uint32) uint64 {
	buf := pinned[p][:n]
	var in input
	var out output
	if err := json.Unmarshal(buf, &in); err != nil {
		out = output{false, "bad input: " + err.Error()}
	} else {
		out = run(in)
	}
	res, _ := json.Marshal(out)
	rp := alloc(uint32(len(res)))
	copy(pinned[rp], res)
	return uint64(rp)<<32 | uint64(len(res))
}

//go:wasmexport spin
func spin() {
	for i := 0; ; i++ {
		_ = i
	}
}

var sink [][]byte

//go:wasmexport hog
func hog(mb uint32) {
	for i := uint32(0); i < mb; i++ {
		sink = append(sink, make([]byte, 1<<20))
	}
}

func main() {}

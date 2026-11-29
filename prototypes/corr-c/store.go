package corrc

// The "minimal state" of model C, as a flat string-keyed KV of small JSON
// records. Key prefixes (each one is a frontier item, see RESULTS.md):
//
//	dd/<event id>            dedup set
//	al/<key>=<value>         alias: local key -> (workflow, attempt)
//	wf/<workflow>            current attempt + open/origin + root start/attrs/events
//	ph/<role>/<local key>    phase record: start (+attrs/events/items), then end once closed
//	pe/<key>=<value>         phases waiting for an alias before they can be emitted
//
// A Store is the only thing that would need to be shared between replicas.

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
)

type Store interface {
	Get(k string, v any) bool
	Put(k string, v any)
	Del(k string)
	Keys(prefix string) []string
	Flush() error
}

// MemStore is an in-memory Store; Flush is a no-op.
type MemStore struct {
	mu sync.Mutex
	m  map[string]json.RawMessage
}

func NewMemStore() *MemStore { return &MemStore{m: map[string]json.RawMessage{}} }

func (s *MemStore) Get(k string, v any) bool {
	s.mu.Lock()
	raw, ok := s.m[k]
	s.mu.Unlock()
	if !ok {
		return false
	}
	return json.Unmarshal(raw, v) == nil
}
func (s *MemStore) Put(k string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	s.m[k] = raw
	s.mu.Unlock()
}
func (s *MemStore) Del(k string) { s.mu.Lock(); delete(s.m, k); s.mu.Unlock() }
func (s *MemStore) Keys(prefix string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.m {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
func (s *MemStore) Flush() error { return nil }

// Size returns (records, bytes) for the cost table.
func (s *MemStore) Size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := 0
	for k, v := range s.m {
		b += len(k) + len(v)
	}
	return len(s.m), b
}

// FileStore is a MemStore persisted as one JSON file, rewritten atomically
// (tmp + rename) on every Flush (= once per processed event).
type FileStore struct {
	*MemStore
	path string
}

func OpenFileStore(path string) (*FileStore, error) {
	fs := &FileStore{MemStore: NewMemStore(), path: path}
	raw, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(raw, &fs.m); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return fs, nil
}

func (f *FileStore) Flush() error {
	f.mu.Lock()
	raw, err := json.Marshal(f.m)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

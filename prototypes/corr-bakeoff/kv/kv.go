// Package kv is the state-store seam (D12). Everything the correlators persist
// goes through Store.Update, one serializable transaction per delivered event.
// A shared backend (Redis with MULTI, Postgres, etcd txn) only has to implement
// these four Tx methods and "Update is atomic and isolated".
package kv

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"

	bolt "go.etcd.io/bbolt"
)

type Tx interface {
	Get(k string) ([]byte, bool)
	Put(k string, v []byte)
	Del(k string)
	// Scan calls fn for every key with the prefix, in key order, until fn returns false.
	Scan(prefix string, fn func(k string, v []byte) bool)
}

type Store interface {
	Update(fn func(Tx) error) error
	Close() error
	// Usage returns (key count, bytes of keys+values).
	Usage() (int, int64)
}

func GetJSON(tx Tx, k string, v any) bool {
	b, ok := tx.Get(k)
	if !ok {
		return false
	}
	return json.Unmarshal(b, v) == nil
}

func PutJSON(tx Tx, k string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	tx.Put(k, b)
}

// ---- in-memory ------------------------------------------------------------

type Mem struct {
	mu     sync.Mutex
	m      map[string][]byte
	NoIsol bool // test knob: Update takes no lock and applies writes immediately (what a non-transactional shared store looks like)
	opmu   sync.Mutex
}

func NewMem() *Mem { return &Mem{m: map[string][]byte{}} }

type memTx struct {
	s     *Mem
	w     map[string][]byte // nil value = delete
	direc bool
}

func (t *memTx) Get(k string) ([]byte, bool) {
	if v, ok := t.w[k]; ok {
		return v, v != nil
	}
	if t.direc {
		t.s.opmu.Lock()
		defer t.s.opmu.Unlock()
	}
	v, ok := t.s.m[k]
	return v, ok
}
func (t *memTx) Put(k string, v []byte) {
	if t.direc {
		t.s.opmu.Lock()
		t.s.m[k] = v
		t.s.opmu.Unlock()
		return
	}
	t.w[k] = v
}
func (t *memTx) Del(k string) {
	if t.direc {
		t.s.opmu.Lock()
		delete(t.s.m, k)
		t.s.opmu.Unlock()
		return
	}
	t.w[k] = nil
}
func (t *memTx) Scan(prefix string, fn func(string, []byte) bool) {
	keys := map[string][]byte{}
	if t.direc {
		t.s.opmu.Lock()
	}
	for k, v := range t.s.m {
		if strings.HasPrefix(k, prefix) {
			keys[k] = v
		}
	}
	if t.direc {
		t.s.opmu.Unlock()
	}
	for k, v := range t.w {
		if strings.HasPrefix(k, prefix) {
			if v == nil {
				delete(keys, k)
			} else {
				keys[k] = v
			}
		}
	}
	ks := make([]string, 0, len(keys))
	for k := range keys {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		if !fn(k, keys[k]) {
			return
		}
	}
}

func (s *Mem) Update(fn func(Tx) error) error {
	if s.NoIsol {
		return fn(&memTx{s: s, direc: true})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &memTx{s: s, w: map[string][]byte{}}
	if err := fn(t); err != nil {
		return err
	}
	for k, v := range t.w {
		if v == nil {
			delete(s.m, k)
		} else {
			s.m[k] = v
		}
	}
	return nil
}
func (s *Mem) Close() error { return nil }
func (s *Mem) Usage() (int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b int64
	for k, v := range s.m {
		b += int64(len(k) + len(v))
	}
	return len(s.m), b
}

// ---- bbolt ----------------------------------------------------------------

var bucket = []byte("s")

type Bolt struct {
	db   *bolt.DB
	Path string
}

func OpenBolt(path string, noSync bool) (*Bolt, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{NoSync: noSync})
	if err != nil {
		return nil, err
	}
	if err := db.Update(func(tx *bolt.Tx) error { _, err := tx.CreateBucketIfNotExists(bucket); return err }); err != nil {
		return nil, err
	}
	return &Bolt{db: db, Path: path}, nil
}

type boltTx struct{ b *bolt.Bucket }

func (t boltTx) Get(k string) ([]byte, bool) {
	v := t.b.Get([]byte(k))
	if v == nil {
		return nil, false
	}
	return append([]byte(nil), v...), true
}
func (t boltTx) Put(k string, v []byte) {
	if err := t.b.Put([]byte(k), v); err != nil {
		panic(err)
	}
}
func (t boltTx) Del(k string) { _ = t.b.Delete([]byte(k)) }
func (t boltTx) Scan(prefix string, fn func(string, []byte) bool) {
	c := t.b.Cursor()
	for k, v := c.Seek([]byte(prefix)); k != nil && strings.HasPrefix(string(k), prefix); k, v = c.Next() {
		if !fn(string(k), append([]byte(nil), v...)) {
			return
		}
	}
}

func (s *Bolt) Update(fn func(Tx) error) error {
	return s.db.Update(func(tx *bolt.Tx) error { return fn(boltTx{tx.Bucket(bucket)}) })
}
func (s *Bolt) Close() error { return s.db.Close() }
func (s *Bolt) Usage() (int, int64) {
	n, b := 0, int64(0)
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucket).ForEach(func(k, v []byte) error { n++; b += int64(len(k) + len(v)); return nil })
	})
	return n, b
}

// FileSize is the size of the bbolt file on disk (includes free pages).
func (s *Bolt) FileSize() int64 {
	var sz int64
	_ = s.db.View(func(tx *bolt.Tx) error { sz = tx.Size(); return nil })
	return sz
}

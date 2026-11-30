package core

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/danielriddell21/tracearr/prototypes/corr-bakeoff/kv"
)

// Enqueue appends spans to the transactional outbox. They are written in the
// same transaction as the state change, so a crash between commit and export
// re-exports them (at-least-once, identical IDs) instead of losing them.
func Enqueue(tx kv.Tx, recs []SpanRec) {
	if len(recs) == 0 {
		return
	}
	var seq int
	if b, ok := tx.Get("ob.seq"); ok {
		seq, _ = strconv.Atoi(string(b))
	}
	for _, r := range recs {
		seq++
		kv.PutJSON(tx, fmt.Sprintf("ob/%012d", seq), r)
	}
	tx.Put("ob.seq", []byte(strconv.Itoa(seq)))
}

// Drain exports and removes everything in the outbox.
func Drain(s kv.Store, sink Sink) error {
	if sink == nil {
		return nil
	}
	return s.Update(func(tx kv.Tx) error {
		var keys []string
		var recs []SpanRec
		tx.Scan("ob/", func(k string, v []byte) bool {
			var r SpanRec
			if json.Unmarshal(v, &r) == nil {
				recs = append(recs, r)
				keys = append(keys, k)
			}
			return true
		})
		for i, r := range recs {
			if err := sink.Emit(r); err != nil {
				return err
			}
			tx.Del(keys[i])
		}
		return nil
	})
}

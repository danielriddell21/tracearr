package defottl

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strings"

	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/ottl/contexts/ottllog"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

type tctx = *ottllog.TransformContext

// ---- SecureEquals(a, b) -> bool (constant time) ------------------------------

type secureEqualsArgs struct {
	A ottl.StringGetter[tctx]
	B ottl.StringGetter[tctx]
}

func newSecureEqualsFactory() ottl.Factory[tctx] {
	return ottl.NewFactory("SecureEquals", &secureEqualsArgs{}, func(_ ottl.FunctionContext, oa ottl.Arguments) (ottl.ExprFunc[tctx], error) {
		args := oa.(*secureEqualsArgs)
		return func(ctx context.Context, t tctx) (any, error) {
			a, err := args.A.Get(ctx, t)
			if err != nil {
				return false, nil // missing header == not equal
			}
			b, err := args.B.Get(ctx, t)
			if err != nil {
				return nil, err
			}
			return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1, nil
		}, nil
	})
}

// ---- VerifyHMAC(signature, payload, secret, algorithm, Optional[prefix]) -> bool

type verifyHMACArgs struct {
	Signature ottl.StringGetter[tctx]
	Payload   ottl.StringGetter[tctx]
	Secret    ottl.StringGetter[tctx]
	Algorithm string
	Prefix    ottl.Optional[string]
}

func newVerifyHMACFactory() ottl.Factory[tctx] {
	return ottl.NewFactory("VerifyHMAC", &verifyHMACArgs{}, func(_ ottl.FunctionContext, oa ottl.Arguments) (ottl.ExprFunc[tctx], error) {
		args := oa.(*verifyHMACArgs)
		var h func() hash.Hash
		switch strings.ToLower(args.Algorithm) {
		case "sha1":
			h = sha1.New
		case "sha256":
			h = sha256.New
		case "sha512":
			h = sha512.New
		default:
			// Load-time error: reported with the statement text by the parser.
			return nil, fmt.Errorf("VerifyHMAC: unsupported algorithm %q (want sha1|sha256|sha512)", args.Algorithm)
		}
		prefix := ""
		if !args.Prefix.IsEmpty() {
			prefix = args.Prefix.Get()
		}
		return func(ctx context.Context, t tctx) (any, error) {
			sig, err := args.Signature.Get(ctx, t)
			if err != nil {
				return false, nil // missing signature header
			}
			body, err := args.Payload.Get(ctx, t)
			if err != nil {
				return nil, err
			}
			sec, err := args.Secret.Get(ctx, t)
			if err != nil {
				return nil, err
			}
			got, ok := strings.CutPrefix(sig, prefix)
			if !ok {
				return false, nil
			}
			gotRaw, err := hex.DecodeString(got)
			if err != nil {
				return false, nil
			}
			m := hmac.New(h, []byte(sec))
			m.Write([]byte(body))
			return hmac.Equal(gotRaw, m.Sum(nil)), nil
		}, nil
	})
}

// ---- Secret(name) -> string ------------------------------------------------
// Keeps secret values out of the statement text (which OTTL prints in errors
// and debug logs).

type secretArgs struct {
	Name string
}

func newSecretFactory(secrets map[string]string) ottl.Factory[tctx] {
	return ottl.NewFactory("Secret", &secretArgs{}, func(_ ottl.FunctionContext, oa ottl.Arguments) (ottl.ExprFunc[tctx], error) {
		args := oa.(*secretArgs)
		v, ok := secrets[args.Name]
		if !ok {
			return nil, fmt.Errorf("Secret: no secret named %q is configured", args.Name)
		}
		return func(context.Context, tctx) (any, error) { return v, nil }, nil
	})
}

// ---- Explode(source, into) editor: the fan-out workaround ------------------
//
// OTTL has no 1->N. This editor reaches the parent plog.ScopeLogs through
// TransformContext.GetScopeSchemaURLItem() (an exported accessor whose
// concrete type happens to be plog.ScopeLogs), sets attributes[into] to
// element 0 on the current record, and appends a copy of the record per
// remaining element with attributes[into] set to that element. The
// appended records are visited later by any loop that re-reads Len() (ours
// does, and so does transformprocessor's). Guard the call with
// `where log.attributes[into] == nil` or clones explode again.

type explodeArgs struct {
	Source ottl.Getter[tctx]
	Into   string
}

var errNoScopeLogs = errors.New("explode: transform context does not expose plog.ScopeLogs")

func newExplodeFactory() ottl.Factory[tctx] {
	return ottl.NewFactory("explode", &explodeArgs{}, func(_ ottl.FunctionContext, oa ottl.Arguments) (ottl.ExprFunc[tctx], error) {
		args := oa.(*explodeArgs)
		return func(ctx context.Context, t tctx) (any, error) {
			v, err := args.Source.Get(ctx, t)
			if err != nil {
				return nil, err
			}
			var s pcommon.Slice
			switch x := v.(type) {
			case pcommon.Slice:
				s = x
			case pcommon.Value:
				if x.Type() != pcommon.ValueTypeSlice {
					return nil, fmt.Errorf("explode: source is %s, not a slice", x.Type())
				}
				s = x.Slice()
			case nil:
				return nil, nil
			default:
				return nil, fmt.Errorf("explode: source is %T, not a slice", v)
			}
			sl, ok := t.GetScopeSchemaURLItem().(plog.ScopeLogs)
			if !ok {
				return nil, errNoScopeLogs
			}
			if s.Len() == 0 {
				return nil, nil
			}
			cur := t.GetLogRecord()
			// Snapshot elements first: s may live in the cache, which the
			// clone loop below does not touch, but be safe.
			elems := pcommon.NewSlice()
			s.CopyTo(elems)
			for i := 1; i < elems.Len(); i++ {
				c := sl.LogRecords().AppendEmpty()
				cur.CopyTo(c)
				elems.At(i).CopyTo(c.Attributes().PutEmpty(args.Into))
				c.Attributes().PutInt(args.Into+"_index", int64(i))
			}
			elems.At(0).CopyTo(cur.Attributes().PutEmpty(args.Into))
			cur.Attributes().PutInt(args.Into+"_index", 0)
			return nil, nil
		}, nil
	})
}

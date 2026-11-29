package netcap

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Mode selects how the tap learns the upstream.
type Mode string

const (
	// ModeReverse: one listener per upstream app; clients are re-pointed at the tap.
	ModeReverse Mode = "reverse"
	// ModeForward: HTTP_PROXY-style; the request line carries an absolute URL.
	// CONNECT is tunnelled opaquely (only host:port is visible).
	ModeForward Mode = "forward"
	// ModeTransparent: iptables REDIRECT in the client's netns; upstream from
	// SO_ORIGINAL_DST (linux), falling back to the Host header.
	ModeTransparent Mode = "transparent"
)

// Tap is an HTTP proxy that tees request and response bodies (capped) and
// hands finished exchanges to Sink asynchronously, off the request path.
// It is fail-open in the sense that capture problems never fail the request;
// it is NOT fail-open if the tap process itself is down (it is in the path).
type Tap struct {
	Mode       Mode
	Upstream   *url.URL          // reverse mode
	DstApp     string            // reverse mode: identity of the upstream app
	SrcApps    map[string]string // client IP -> app name (static config)
	ResolveSrc bool              // reverse-DNS the client IP (docker DNS answers PTR with container.network)
	MaxBody    int               // capture cap per body; larger bodies stream through, captured part truncated
	Sink       func(*Exchange)
	// Now is the event clock (request start). nil = time.Now. Tests inject the
	// fixture `at` from X-Fixture-At (README rule 8).
	Now func(*http.Request) time.Time

	rp      *httputil.ReverseProxy
	once    sync.Once
	dnsMu   sync.Mutex
	dnsMemo map[string]string
}

type ctxKey int

const (
	keyExchange ctxKey = iota
	keyOrigDst
)

func (t *Tap) init() {
	t.once.Do(func() {
		if t.MaxBody == 0 {
			t.MaxBody = 1 << 20
		}
		t.dnsMemo = map[string]string{}
		t.rp = &httputil.ReverseProxy{
			Rewrite:        t.rewrite,
			ModifyResponse: t.modifyResponse,
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if x, ok := r.Context().Value(keyExchange).(*Exchange); ok {
					x.Resp.Status = http.StatusBadGateway
					x.End = x.Start.Add(time.Since(x.wall))
					t.emit(x)
				}
				log.Printf("netcap: upstream error: %v", err)
				w.WriteHeader(http.StatusBadGateway)
			},
			// Flush immediately so streaming responses are not delayed by the tap.
			FlushInterval: -1,
		}
	})
}

func (t *Tap) rewrite(pr *httputil.ProxyRequest) {
	switch t.Mode {
	case ModeReverse:
		pr.SetURL(t.Upstream)
		pr.Out.Host = pr.In.Host // keep the client's Host (apps may check it)
	case ModeForward:
		u := *pr.In.URL
		pr.Out.URL = &u
		pr.Out.Host = u.Host
	case ModeTransparent:
		hostport := pr.In.Host
		if od, ok := pr.In.Context().Value(keyOrigDst).(string); ok && od != "" {
			hostport = od
		}
		pr.Out.URL.Scheme = "http"
		pr.Out.URL.Host = hostport
	}
	pr.Out.Header.Del("Proxy-Connection")
	pr.Out.Header.Del("Proxy-Authorization")
}

// capBuf keeps at most max bytes but accepts everything written.
type capBuf struct {
	bytes.Buffer
	max       int
	truncated bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); room > 0 {
		if len(p) > room {
			c.Buffer.Write(p[:room])
			c.truncated = true
		} else {
			c.Buffer.Write(p)
		}
	} else if len(p) > 0 {
		c.truncated = true
	}
	return len(p), nil
}

type teeCloser struct {
	io.Reader
	c       io.Closer
	onClose func()
	once    sync.Once
}

func (t *teeCloser) Close() error {
	err := t.c.Close()
	t.once.Do(t.onClose)
	return err
}

func (t *Tap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.init()
	if t.Mode == ModeForward && r.Method == http.MethodConnect {
		t.tunnel(w, r)
		return
	}
	if t.Mode == ModeForward && !r.URL.IsAbs() {
		http.Error(w, "netcap forward proxy: absolute URL required", http.StatusBadRequest)
		return
	}
	x := &Exchange{Start: time.Now(), wall: time.Now()}
	if t.Now != nil {
		x.Start = t.Now(r)
	}
	x.Conn.Src = r.RemoteAddr
	x.Conn.SrcApp = t.srcApp(r.RemoteAddr)
	x.Conn.DstApp = t.DstApp
	if t.Mode != ModeReverse {
		x.Conn.DstApp = hostOnly(r.Host)
	}
	u := *r.URL
	x.Req = Req{Method: r.Method, URL: &u, Proto: r.Proto, Headers: r.Header.Clone()}
	if x.Req.Headers.Get("Host") == "" {
		x.Req.Headers.Set("Host", r.Host)
	}
	reqBuf := &capBuf{max: t.MaxBody}
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = &teeCloser{Reader: io.TeeReader(r.Body, reqBuf), c: r.Body, onClose: func() {}}
	}
	ctx := context.WithValue(r.Context(), keyExchange, x)
	x.Req.Body = nil
	// stash the buffer so modifyResponse can finalise it
	ctx = context.WithValue(ctx, keyReqBuf, reqBuf)
	t.rp.ServeHTTP(w, r.WithContext(ctx))
}

const keyReqBuf ctxKey = 99

func (t *Tap) modifyResponse(resp *http.Response) error {
	ctx := resp.Request.Context()
	x, _ := ctx.Value(keyExchange).(*Exchange)
	reqBuf, _ := ctx.Value(keyReqBuf).(*capBuf)
	if x == nil {
		return nil
	}
	x.Conn.Dst = resp.Request.URL.Host
	x.Resp.Status = resp.StatusCode
	x.Resp.Headers = resp.Header.Clone()
	respBuf := &capBuf{max: t.MaxBody}
	finish := func() {
		x.End = x.Start.Add(time.Since(x.wall))
		if reqBuf != nil {
			x.Req.Body = reqBuf.Bytes()
			x.Truncate = x.Truncate || reqBuf.truncated
		}
		x.Resp.Body = respBuf.Bytes()
		x.Truncate = x.Truncate || respBuf.truncated
		if strings.EqualFold(x.Resp.Headers.Get("Content-Encoding"), "gzip") && !respBuf.truncated {
			if zr, err := gzip.NewReader(bytes.NewReader(x.Resp.Body)); err == nil {
				if dec, err := io.ReadAll(io.LimitReader(zr, int64(t.MaxBody))); err == nil {
					x.Resp.Body = dec
				}
			}
		}
		t.emit(x)
	}
	resp.Body = &teeCloser{Reader: io.TeeReader(resp.Body, respBuf), c: resp.Body, onClose: finish}
	return nil
}

func (t *Tap) emit(x *Exchange) {
	if t.Sink != nil {
		go t.Sink(x) // async: rule processing never adds request latency
	}
}

func (t *Tap) tunnel(w http.ResponseWriter, r *http.Request) {
	x := &Exchange{Start: time.Now()}
	x.Conn = Conn{Src: r.RemoteAddr, SrcApp: t.srcApp(r.RemoteAddr), DstApp: hostOnly(r.Host), Dst: r.Host, TLS: true}
	x.Req = Req{Method: "CONNECT", URL: &url.URL{Host: r.Host}, Headers: http.Header{}}
	up, err := net.DialTimeout("tcp", r.Host, 10*time.Second)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "no hijack", http.StatusInternalServerError)
		return
	}
	cc, _, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	cc.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	x.Resp.Status = 200
	go func() {
		defer up.Close()
		defer cc.Close()
		done := make(chan struct{}, 2)
		go func() { io.Copy(up, cc); done <- struct{}{} }()
		go func() { io.Copy(cc, up); done <- struct{}{} }()
		<-done
		x.End = time.Now()
		t.emit(x) // opaque: only host:port and duration
	}()
}

func hostOnly(hp string) string {
	if h, _, err := net.SplitHostPort(hp); err == nil {
		return h
	}
	return hp
}

func (t *Tap) srcApp(remote string) string {
	ip := hostOnly(remote)
	if a, ok := t.SrcApps[ip]; ok {
		return a
	}
	if !t.ResolveSrc {
		return ""
	}
	t.dnsMu.Lock()
	defer t.dnsMu.Unlock()
	if a, ok := t.dnsMemo[ip]; ok {
		return a
	}
	name := ""
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if names, err := net.DefaultResolver.LookupAddr(ctx, ip); err == nil && len(names) > 0 {
		// docker: "proj-sonarr-1.proj_default." -> "proj-sonarr-1"
		name = strings.SplitN(strings.TrimSuffix(names[0], "."), ".", 2)[0]
	}
	t.dnsMemo[ip] = name
	return name
}

// ConnContext stores SO_ORIGINAL_DST for transparent mode (see origdst_linux.go).
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	if od := originalDst(c); od != "" {
		return context.WithValue(ctx, keyOrigDst, od)
	}
	return ctx
}

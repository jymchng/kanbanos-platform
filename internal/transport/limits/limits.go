// Package limits bounds how long clients can occupy the HTTP servers. Every
// request is limited by the server's read and write timeouts; a route that
// has to outlive them says so with LongLived or Transfer.
package limits

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/kanbanos/platform/internal/shared/dbwait"
)

// Config holds the timeouts of one HTTP server. Zero means no limit.
type Config struct {
	ReadHeader time.Duration // until the request headers have arrived
	Read       time.Duration // until the request body has arrived
	Write      time.Duration // until the response is written
	Idle       time.Duration // between requests on one connection
	Transfer   time.Duration // replaces Read and Write for attachment bytes
}

// FromEnv reads the HTTP_*_TIMEOUT settings.
func FromEnv(logger *slog.Logger) Config {
	read := func(key string, def time.Duration) time.Duration {
		raw := os.Getenv(key)
		if raw == "" {
			return def
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			logger.Warn("invalid "+key+", using the default", "value", raw, "default", def.String())
			return def
		}
		return d
	}
	return Config{
		ReadHeader: read("HTTP_READ_HEADER_TIMEOUT", 10*time.Second),
		Read:       read("HTTP_READ_TIMEOUT", 2*time.Minute),
		Write:      read("HTTP_WRITE_TIMEOUT", 2*time.Minute),
		Idle:       read("HTTP_IDLE_TIMEOUT", 2*time.Minute),
		Transfer:   read("HTTP_TRANSFER_TIMEOUT", 15*time.Minute),
	}
}

// Server returns an HTTP server with the configured timeouts.
func (c Config) Server(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: c.ReadHeader, ReadTimeout: c.Read, WriteTimeout: c.Write, IdleTimeout: c.Idle,
	}
}

// LongLived exempts a stream or long poll: it may stay open for as long as
// the client does. The read timeout still covers the request body, and the
// write timeout applies to each write, so a client that stops reading is
// still disconnected.
func LongLived(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		// The server keeps reading after the body to notice a disconnect, so
		// an expired read deadline would cancel the request.
		endRead := func() { _ = rc.SetReadDeadline(time.Time{}) }
		if r.Body == nil || r.Body == http.NoBody {
			endRead()
		} else {
			r.Body = &bodyWatcher{ReadCloser: r.Body, atEOF: endRead}
		}
		_ = rc.SetWriteDeadline(time.Time{})
		var perWrite time.Duration
		if srv, ok := r.Context().Value(http.ServerContextKey).(*http.Server); ok {
			perWrite = srv.WriteTimeout
		}
		next(&longLivedWriter{ResponseWriter: w, rc: rc, perWrite: perWrite}, r)
	}
}

type bodyWatcher struct {
	io.ReadCloser
	atEOF func()
}

func (b *bodyWatcher) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.atEOF()
	}
	return n, err
}

type longLivedWriter struct {
	http.ResponseWriter
	rc       *http.ResponseController
	perWrite time.Duration
}

func (w *longLivedWriter) extend() {
	if w.perWrite > 0 {
		_ = w.rc.SetWriteDeadline(time.Now().Add(w.perWrite))
	}
}

func (w *longLivedWriter) Write(p []byte) (int, error) {
	w.extend()
	return w.ResponseWriter.Write(p)
}

func (w *longLivedWriter) Flush() {
	w.extend()
	_ = w.rc.Flush()
}

func (w *longLivedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Transfer gives a route that moves attachment bytes its own limit for the
// whole request and response, for clients on slow connections.
func Transfer(limit time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var deadline time.Time
		if limit > 0 {
			deadline = time.Now().Add(limit)
		}
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(deadline)
		_ = rc.SetWriteDeadline(deadline)
		next(w, r)
	}
}

// retryAfterSeconds is sent with every 503 for a busy database.
const retryAfterSeconds = 2

// Unavailable answers 503 with Retry-After and the given JSON body when the
// handler reports an error after a wait for a database connection timed out,
// whatever that error became on the way: a lookup that got no connection must
// not tell the client that its token or permission is invalid.
func Unavailable(body string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, wait := dbwait.Watch(r.Context())
		next.ServeHTTP(&unavailableWriter{ResponseWriter: w, wait: wait, body: body}, r.WithContext(ctx))
	})
}

type unavailableWriter struct {
	http.ResponseWriter
	wait              *dbwait.Watched
	body              string
	started, replaced bool
}

func (w *unavailableWriter) WriteHeader(status int) {
	if w.replaced {
		return
	}
	if !w.started && status >= http.StatusBadRequest && w.wait.TimedOut() {
		w.replaced = true
		h := w.Header()
		for _, name := range []string{"Content-Length", "ETag", "WWW-Authenticate"} {
			h.Del(name)
		}
		h.Set("Content-Type", "application/json")
		h.Set("Retry-After", strconv.Itoa(retryAfterSeconds))
		w.ResponseWriter.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w.ResponseWriter, w.body)
		return
	}
	w.started = w.started || status >= http.StatusOK
	w.ResponseWriter.WriteHeader(status)
}

func (w *unavailableWriter) Write(p []byte) (int, error) {
	if w.replaced {
		return len(p), nil
	}
	w.started = true
	return w.ResponseWriter.Write(p)
}

// Flush and Hijack are asserted by streaming handlers and gorilla/websocket,
// which do not use Unwrap.
func (w *unavailableWriter) Flush() {
	w.started = true
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *unavailableWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *unavailableWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

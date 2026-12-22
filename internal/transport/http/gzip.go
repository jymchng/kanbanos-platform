package http

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// gzipMinSize is the smallest JSON response worth compressing. Small
// envelopes (errors, single objects) grow under gzip, so they stay identity.
const gzipMinSize = 1024

// gzipMiddleware negotiates gzip for large JSON responses. It buffers only
// until it can decide: once the body reaches gzipMinSize it switches to a
// gzip stream, while small bodies, non-JSON responses, HEAD/204/304 and
// handlers that flush or hijack (SSE, WebSocket) pass through unchanged.
//
// Content negotiation is advertised with Vary: Accept-Encoding on every
// negotiable response, compressed or not, so caches never reuse an identity
// response for a gzip client (or the reverse). When a response is compressed,
// a strong ETag is downgraded to a weak validator (the bytes differ, the
// representation is semantically the same) and any Content-Length is dropped
// because it described the uncompressed body.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gw := &gzipResponseWriter{ResponseWriter: w, req: r}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

// acceptsGzip parses Accept-Encoding, honoring q-values and the * wildcard.
func acceptsGzip(header string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	gzipQ, starQ := -1.0, -1.0
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		coding := strings.ToLower(strings.TrimSpace(fields[0]))
		q := 1.0
		for _, param := range fields[1:] {
			param = strings.TrimSpace(param)
			if len(param) >= 2 && strings.EqualFold(param[:2], "q=") {
				if v, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64); err == nil {
					q = v
				}
			}
		}
		switch coding {
		case "gzip":
			gzipQ = q
		case "*":
			starQ = q
		}
	}
	if gzipQ >= 0 {
		return gzipQ > 0
	}
	return starQ > 0
}

type gzipResponseWriter struct {
	http.ResponseWriter
	req *http.Request

	status      int
	wroteHeader bool
	decided     bool
	compress    bool
	buf         bytes.Buffer
	gz          *gzip.Writer
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	// Informational responses are interim; the final header still follows.
	if code >= 100 && code < 200 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.wroteHeader = true
	w.status = code
	// No body is possible (or allowed): commit the headers now.
	if code < 200 || code == http.StatusNoContent || code == http.StatusNotModified ||
		w.req.Method == http.MethodHead {
		w.commit(false)
		return
	}
	if !w.mayCompress() {
		w.commit(false)
	}
}

// mayCompress reports whether the response so far is a candidate for gzip.
// The final decision still waits for the body to reach gzipMinSize.
func (w *gzipResponseWriter) mayCompress() bool {
	h := w.Header()
	if !acceptsGzip(w.req.Header.Get("Accept-Encoding")) {
		return false
	}
	if h.Get("Content-Encoding") != "" {
		return false
	}
	if strings.Contains(strings.ToLower(h.Get("Cache-Control")), "no-transform") {
		return false
	}
	return isJSONContentType(h.Get("Content-Type"))
}

func isJSONContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	return ct == "application/json" || strings.HasPrefix(ct, "application/json;")
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.decided {
		if w.compress {
			return w.gz.Write(p)
		}
		return w.ResponseWriter.Write(p)
	}
	_, _ = w.buf.Write(p)
	if w.buf.Len() >= gzipMinSize {
		w.commit(true)
	}
	return len(p), nil
}

// commit sends the headers once and switches to the chosen representation.
func (w *gzipResponseWriter) commit(compress bool) {
	if w.decided {
		return
	}
	w.decided = true
	w.compress = compress
	h := w.Header()
	if isJSONContentType(h.Get("Content-Type")) || w.status == http.StatusNotModified || h.Get("ETag") != "" {
		addVary(h, "Accept-Encoding")
	}
	if compress {
		// The handler's Content-Length and ETag describe the identity body.
		h.Del("Content-Length")
		if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") {
			h.Set("ETag", "W/"+etag)
		}
		h.Set("Content-Encoding", "gzip")
		w.ResponseWriter.WriteHeader(w.status)
		w.gz = gzip.NewWriter(w.ResponseWriter)
		if w.buf.Len() > 0 {
			_, _ = w.gz.Write(w.buf.Bytes())
			w.buf.Reset()
		}
		return
	}
	w.ResponseWriter.WriteHeader(w.status)
	if w.buf.Len() > 0 {
		_, _ = w.ResponseWriter.Write(w.buf.Bytes())
		w.buf.Reset()
	}
}

// finish flushes a short buffered response and closes the gzip stream.
func (w *gzipResponseWriter) finish() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.decided {
		w.commit(false)
	}
	if w.gz != nil {
		_ = w.gz.Close()
	}
}

// Flush is called by streaming handlers (SSE). Committing identity first
// keeps an unbounded stream from being buffered forever.
func (w *gzipResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.decided {
		w.commit(false)
	}
	if w.compress {
		_ = w.gz.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack is required by WebSocket upgrades; it also gives up on compression.
// The handshake writes its own response on the hijacked connection, so no
// header may be sent here.
func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.decided = true
	} else if !w.decided {
		w.commit(false)
	}
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// Unwrap keeps the underlying writer reachable for http.ResponseController.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// addVary appends value to Vary without duplicating it.
func addVary(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

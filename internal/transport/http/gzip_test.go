package http

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func jsonHandler(body string, headers map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	})
}

func serve(h http.Handler, acceptEncoding string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	return string(out)
}

func TestAcceptsGzip(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"GZip;q=0.5", true},
		{"gzip;q=0", false},
		{"br", false},
		{"*", true},
		{"*;q=0", false},
		{"br, *;q=0.5", true},
		{"gzip;q=0, *;q=1", false},
		{"deflate;q=0.2, gzip;q=0.8", true},
	}
	for _, tc := range cases {
		if got := acceptsGzip(tc.header); got != tc.want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestGzipCompressesLargeJSON(t *testing.T) {
	body := `{"data":"` + strings.Repeat("a", 2048) + `"}`
	h := gzipMiddleware(jsonHandler(body, map[string]string{
		"Content-Length": "9999", // stale on purpose: it describes the identity body
		"ETag":           `"abc"`,
		"Vary":           "Origin",
	}))
	rec := serve(h, "gzip")

	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Errorf("Content-Length = %q, want it dropped for a compressed body", got)
	}
	if got := rec.Header().Get("ETag"); got != `W/"abc"` {
		t.Errorf("ETag = %q, want weak W/\"abc\"", got)
	}
	vary := strings.Join(rec.Header().Values("Vary"), ",")
	if !strings.Contains(vary, "Origin") || !strings.Contains(vary, "Accept-Encoding") {
		t.Errorf("Vary = %q, want Origin and Accept-Encoding", vary)
	}
	if got := gunzip(t, rec.Body.Bytes()); got != body {
		t.Errorf("decompressed body mismatch: %d bytes", len(got))
	}
}

func TestGzipKeepsSmallJSONIdentity(t *testing.T) {
	body := `{"data":"small"}`
	h := gzipMiddleware(jsonHandler(body, map[string]string{"Content-Length": "15"}))
	rec := serve(h, "gzip")

	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("Content-Encoding = %q, want none for a small body", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "15" {
		t.Errorf("Content-Length = %q, want the handler's 15", got)
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
		t.Error("Vary must advertise Accept-Encoding even when the body stays identity")
	}
	if got := rec.Body.String(); got != body {
		t.Errorf("body = %q, want %q", got, body)
	}
}

func TestGzipSkipsWhenNotNegotiated(t *testing.T) {
	body := `{"data":"` + strings.Repeat("a", 2048) + `"}`
	for _, header := range []string{"", "br", "gzip;q=0"} {
		rec := serve(gzipMiddleware(jsonHandler(body, nil)), header)
		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Errorf("Accept-Encoding %q: Content-Encoding = %q, want none", header, got)
		}
		if got := rec.Body.String(); got != body {
			t.Errorf("Accept-Encoding %q: body changed", header)
		}
		if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Errorf("Accept-Encoding %q: Vary must still advertise Accept-Encoding", header)
		}
	}
}

func TestGzipSkipsNonJSON(t *testing.T) {
	body := strings.Repeat("a", 2048)
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, body)
	}))
	rec := serve(h, "gzip")
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("Content-Encoding = %q, want none for text/plain", got)
	}
	if got := rec.Header().Get("Vary"); got != "" {
		t.Errorf("Vary = %q, want none for a non-negotiable response", got)
	}
}

func TestGzipSkipsAlreadyEncoded(t *testing.T) {
	body := `{"data":"` + strings.Repeat("a", 2048) + `"}`
	h := gzipMiddleware(jsonHandler(body, map[string]string{"Content-Encoding": "br"}))
	rec := serve(h, "gzip")
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Errorf("Content-Encoding = %q, want the handler's br", got)
	}
}

func TestGzipSkipsNoTransform(t *testing.T) {
	body := `{"data":"` + strings.Repeat("a", 2048) + `"}`
	h := gzipMiddleware(jsonHandler(body, map[string]string{"Cache-Control": "no-transform"}))
	rec := serve(h, "gzip")
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("Content-Encoding = %q, want none under no-transform", got)
	}
}

func TestGzipConditionalETag(t *testing.T) {
	payload := map[string]string{"blob": strings.Repeat("x", 2048)}
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSONConditional(w, r, payload)
	}))

	first := serve(h, "gzip")
	etag := first.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("compressed ETag = %q, want a weak validator", etag)
	}
	if first.Code != http.StatusOK || gunzip(t, first.Body.Bytes()) == "" {
		t.Fatalf("first response = %d, want a compressed 200", first.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("revalidation = %d, want 304", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("304 body = %q, want empty", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("304 Content-Encoding = %q, want none", got)
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
		t.Error("304 must carry Vary: Accept-Encoding")
	}
}

func TestGzipFlushStreamsIdentity(t *testing.T) {
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "data: two\n\n")
		w.(http.Flusher).Flush()
	}))
	rec := serve(h, "gzip")
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("Content-Encoding = %q, want none after a flush", got)
	}
	if got := rec.Body.String(); got != "data: one\n\ndata: two\n\n" {
		t.Errorf("stream body = %q", got)
	}
}

type hijackableRecorder struct {
	*httptest.ResponseRecorder
	statuses []int
	hijacked bool
}

func (h *hijackableRecorder) WriteHeader(code int) {
	h.statuses = append(h.statuses, code)
	h.ResponseRecorder.WriteHeader(code)
}

func (h *hijackableRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h.hijacked = true
	return nil, nil, nil
}

func TestGzipHijackWritesNoHeaders(t *testing.T) {
	rec := &hijackableRecorder{ResponseRecorder: httptest.NewRecorder()}
	h := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, _, err := w.(http.Hijacker).Hijack(); err != nil {
			t.Fatalf("hijack: %v", err)
		}
	}))
	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)

	if !rec.hijacked {
		t.Fatal("underlying Hijack was not called")
	}
	if len(rec.statuses) != 0 {
		t.Errorf("headers written before hijack: %v", rec.statuses)
	}
}

package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSocketAndDirectoryModes(t *testing.T) {
	dir := shortDir(t)
	path := filepath.Join(dir, "nested", "b.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != SocketDirMode {
		t.Errorf("directory mode = %o, want %o", got, SocketDirMode)
	}
	sockInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sockInfo.Mode().Perm(); got != SocketMode {
		t.Errorf("socket mode = %o, want %o", got, SocketMode)
	}
	if sockInfo.Mode()&os.ModeSocket == 0 {
		t.Error("the path is not a socket")
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	dir := shortDir(t)
	path := filepath.Join(dir, "b.sock")
	old, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = old.Close()

	ln, err := Listen(path)
	if err != nil {
		t.Fatalf("a stale socket was not replaced: %v", err)
	}
	_ = ln.Close()
}

func TestListenRefusesForeignFiles(t *testing.T) {
	dir := shortDir(t)
	regular := filepath.Join(dir, "not-a-socket")
	if err := os.WriteFile(regular, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(regular); err == nil {
		t.Error("a regular file was replaced")
	}
	if raw, err := os.ReadFile(regular); err != nil || string(raw) != "keep" {
		t.Errorf("the regular file changed: %q, %v", raw, err)
	}

	live := filepath.Join(dir, "live.sock")
	ln, err := Listen(live)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if _, err := Listen(live); err == nil {
		t.Error("a socket in use was replaced")
	}
}

func TestPeerAddressChecks(t *testing.T) {
	dir := shortDir(t)
	if err := checkPeerAddress("relative.sock", nil); err == nil {
		t.Error("a relative path was accepted")
	}
	if err := checkPeerAddress(filepath.Join(dir, "missing.sock"), nil); err == nil {
		t.Error("a missing path was accepted")
	}
	regular := filepath.Join(dir, "file")
	if err := os.WriteFile(regular, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkPeerAddress(regular, nil); err == nil {
		t.Error("a regular file was accepted")
	}
	path := filepath.Join(dir, "peer.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if err := checkPeerAddress(path, nil); err != nil {
		t.Errorf("a socket of ours was refused: %v", err)
	}
}

// socketPair returns the two ends of a connected Unix socket.
func socketPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	path := filepath.Join(shortDir(t), "pair.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	dialed, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	peer := <-accepted
	t.Cleanup(func() { _ = dialed.Close(); _ = peer.Close() })
	return dialed, peer
}

func TestFrameRoundTripAndLimits(t *testing.T) {
	a, b := socketPair(t)
	ca, cb := NewConn(a), NewConn(b)

	body := json.RawMessage(`{"text":"line\nbreak"}`)
	// The write side refuses a frame above the limit and writes nothing.
	if err := ca.Write(Frame{ID: "2", Op: OpSend, Body: json.RawMessage(`"` + strings.Repeat("x", MaxFrame) + `"`)}, time.Second); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("writing an oversized frame: %v", err)
	}
	if err := ca.Write(Frame{ID: "1", Op: OpSend, Body: body}, time.Second); err != nil {
		t.Fatal(err)
	}
	f, err := cb.Read(MaxFrame)
	if err != nil || f.ID != "1" || f.V != ProtocolVersion || string(f.Body) != string(body) {
		t.Fatalf("frame = %+v, %v", f, err)
	}

	if _, err := a.Write([]byte("{\"v\":2,\"op\":\"ping\"}\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := cb.Read(MaxFrame); !errors.Is(err, ErrVersion) {
		t.Errorf("wrong version: %v", err)
	}
	if _, err := a.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := cb.Read(MaxFrame); !errors.Is(err, ErrMalformed) {
		t.Errorf("malformed frame: %v", err)
	}
	if _, err := a.Write(append(bytes.Repeat([]byte("x"), MaxFrame+2), '\n')); err != nil {
		t.Fatal(err)
	}
	if _, err := cb.Read(MaxFrame); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("long line: %v", err)
	}
}

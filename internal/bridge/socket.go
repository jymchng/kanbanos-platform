package bridge

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	// MaxSocketPath is the longest path a Linux socket address holds.
	MaxSocketPath = 107
	// SocketDirMode and SocketMode keep the socket private to its owner.
	SocketDirMode = 0o700
	SocketMode    = 0o600
)

// DefaultHostID is the host name reduced to what the endpoint registry
// accepts, so bridges on one machine share it.
func DefaultHostID() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "host"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == ':':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "host"
	}
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

// DefaultSocketPath is $XDG_RUNTIME_DIR/kanbanos/<username>-<session>.sock.
// The runtime directory is per user and private, so the socket is too.
func DefaultSocketPath(username, session string) (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set; pass --socket or set KANBANOS_BRIDGE_SOCKET")
	}
	if username == "" || session == "" {
		return "", errors.New("a username and a session label are needed for the default socket path; pass --socket")
	}
	return filepath.Join(dir, "kanbanos", safeName(username)+"-"+safeName(session)+".sock"), nil
}

// safeName keeps a name usable in a file name.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

// CheckSocketPath validates the shape of a socket path.
func CheckSocketPath(path string) error {
	switch {
	case path == "":
		return errors.New("the socket path is empty")
	case !filepath.IsAbs(path):
		return errors.New("the socket path must be absolute")
	case len(path) > MaxSocketPath:
		return fmt.Errorf("the socket path is longer than %d bytes", MaxSocketPath)
	case strings.ContainsRune(path, 0):
		return errors.New("the socket path contains a NUL byte")
	case filepath.Clean(path) != path:
		return errors.New("the socket path must be normalized")
	case path == "/":
		return errors.New("the socket path must not be /")
	}
	return nil
}

// Listen creates the bridge socket. The directory is made private, an existing
// socket is replaced only when nobody is listening on it and it belongs to the
// current user, and the socket itself ends up 0600.
func Listen(path string) (net.Listener, error) {
	if err := CheckSocketPath(path); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, SocketDirMode); err != nil {
		return nil, fmt.Errorf("create socket directory: %w", err)
	}
	if err := tidyDir(dir); err != nil {
		return nil, err
	}
	if err := clearStale(path); err != nil {
		return nil, err
	}
	old := syscall.Umask(0o077)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, SocketMode); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("set socket mode: %w", err)
	}
	return ln, nil
}

// tidyDir makes sure the socket directory is a private directory of ours.
func tidyDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect socket directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	uid, ok := fileOwner(info)
	if !ok || uid != uint32(os.Getuid()) {
		return fmt.Errorf("%s is not owned by the current user", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, SocketDirMode); err != nil {
			return fmt.Errorf("make the socket directory private: %w", err)
		}
	}
	return nil
}

// clearStale removes path if it is a socket of ours that nobody listens on.
func clearStale(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket; refusing to replace it", path)
	}
	uid, ok := fileOwner(info)
	if !ok || uid != uint32(os.Getuid()) {
		return fmt.Errorf("%s is not owned by the current user; refusing to replace it", path)
	}
	c, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err == nil {
		_ = c.Close()
		return fmt.Errorf("another bridge is already listening on %s", path)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT) {
		return fmt.Errorf("cannot tell whether %s is in use (%v); refusing to replace it", path, err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove the stale socket: %w", err)
	}
	return nil
}

// RemoveSocket removes path if it is still a socket of ours.
func RemoveSocket(path string) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return
	}
	if uid, ok := fileOwner(info); ok && uid == uint32(os.Getuid()) {
		_ = os.Remove(path)
	}
}

// fileOwner returns the user id that owns info.
func fileOwner(info os.FileInfo) (uint32, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// checkPeerAddress validates a published peer address before dialing it. The
// address is untrusted input: it must be an absolute, normalized socket path
// of a socket owned by an allowed user.
func checkPeerAddress(path string, extraUIDs []uint32) error {
	if err := CheckSocketPath(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("the peer socket is not available: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("the peer address is not a socket")
	}
	uid, ok := fileOwner(info)
	if !ok {
		return errors.New("the peer socket owner cannot be determined")
	}
	allowed := uid == uint32(os.Getuid())
	for _, candidate := range extraUIDs {
		if uid == candidate {
			allowed = true
		}
	}
	if !allowed {
		return errors.New("the peer socket is owned by another user")
	}
	return nil
}

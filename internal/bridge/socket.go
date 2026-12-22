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

// Listen creates the bridge socket. Missing directories are created private. An
// existing socket is replaced only when nobody listens on it and it belongs to
// the current user. The socket is 0600, or open to every user when shared is
// set; the bridge then relies on the peer credentials of each connection.
func Listen(path string, shared bool) (*Listener, error) {
	if err := CheckSocketPath(path); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	dirMode, mode := os.FileMode(SocketDirMode), os.FileMode(SocketMode)
	if shared {
		dirMode, mode = 0o711, 0o666
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, fmt.Errorf("create socket directory: %w", err)
	}
	if err := checkDir(dir); err != nil {
		return nil, err
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := clearStale(path); err != nil {
		return nil, err
	}
	old := syscall.Umask(0o077)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	ln.SetUnlinkOnClose(false)
	if err := os.Chmod(path, mode); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("set socket mode: %w", err)
	}
	pin, err := os.OpenFile(path, oPath|syscall.O_NOFOLLOW, 0)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("inspect the new socket: %w", err)
	}
	return &Listener{UnixListener: ln, path: path, pin: pin}, nil
}

// Listener is a socket that Remove deletes only if it is still the one that
// was created.
type Listener struct {
	*net.UnixListener
	path string
	// pin holds the file, not a connection. While it is open the inode number
	// cannot be given to a successor's socket, so comparing it is reliable.
	pin *os.File
}

// oPath is Linux's O_PATH, which package syscall does not name.
const oPath = 0x200000

// Remove deletes the socket file, unless another program replaced it.
func (l *Listener) Remove() {
	defer func() { _ = l.pin.Close() }()
	mine, err := l.pin.Stat()
	if err != nil {
		return
	}
	if info, err := os.Lstat(l.path); err == nil && os.SameFile(info, mine) {
		_ = os.Remove(l.path)
	}
}

// checkDir refuses a directory in which another user could replace the socket.
func checkDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("inspect socket directory: %w", err)
	}
	uid, ok := fileOwner(info)
	if !ok || (uid != 0 && uid != uint32(os.Getuid())) {
		return fmt.Errorf("%s belongs to another user", dir)
	}
	if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return fmt.Errorf("%s is writable by other users; use a private directory", dir)
	}
	return nil
}

// lockDir keeps two bridges from judging the same socket stale at once.
func lockDir(dir string) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open socket directory: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock socket directory: %w", err)
	}
	return func() { _ = f.Close() }, nil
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

// fileOwner returns the user id that owns info.
func fileOwner(info os.FileInfo) (uint32, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

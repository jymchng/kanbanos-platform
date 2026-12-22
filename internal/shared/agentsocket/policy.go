// Package agentsocket decides which Unix domain sockets KanbanOS may connect
// to on behalf of an agent, and connects to them.
//
// Paths come from agents and are untrusted: the service can reach sockets
// (such as Docker's) that agents must not reach through it. A path is accepted
// only if it names a socket below an allowed directory, owned by an allowed
// user. Dial repeats every check and connects to the very inode it checked.
package agentsocket

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// EnvDirs lists the allowed directories, comma separated.
	EnvDirs = "AGENT_EVENT_SOCKET_DIRS"
	// EnvUIDs lists allowed socket owners besides the service's own user.
	EnvUIDs = "AGENT_EVENT_SOCKET_UIDS"

	// MaxPath is the longest path a Linux socket address can hold.
	MaxPath = 107
)

// Error is a refusal whose text is safe to show to the agent: it never says
// anything about files outside the allowed directories.
type Error struct{ Reason string }

func (e *Error) Error() string { return e.Reason }

func refuse(format string, args ...any) error { return &Error{Reason: fmt.Sprintf(format, args...)} }

var errOutside = &Error{Reason: "the path is outside the allowed socket directories"}

// Policy is the set of allowed directories and socket owners.
type Policy struct {
	dirs []string
	uids map[uint32]bool
	// peerUID reads the listening process's user; tests replace it.
	peerUID func(conn *netConn) (uint32, error)
}

// New builds a policy. The service's own user is always an allowed owner.
func New(dirs []string, extraUIDs []uint32) (*Policy, error) {
	p := &Policy{uids: map[uint32]bool{uint32(os.Getuid()): true}, peerUID: peerUID}
	for _, dir := range dirs {
		clean := filepath.Clean(dir)
		if !filepath.IsAbs(dir) || clean == "/" {
			return nil, fmt.Errorf("%s: %q must be an absolute directory other than /", EnvDirs, dir)
		}
		p.dirs = append(p.dirs, clean)
	}
	if len(p.dirs) == 0 {
		return nil, fmt.Errorf("%s names no directory", EnvDirs)
	}
	for _, uid := range extraUIDs {
		p.uids[uid] = true
	}
	return p, nil
}

// FromEnv reads the policy from the environment. It returns nil without an
// error when EnvDirs is unset, which turns socket delivery off.
func FromEnv(getenv func(string) string) (*Policy, error) {
	dirs := splitList(getenv(EnvDirs))
	if len(dirs) == 0 {
		return nil, nil
	}
	var uids []uint32
	for _, raw := range splitList(getenv(EnvUIDs)) {
		uid, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a numeric user id", EnvUIDs, raw)
		}
		uids = append(uids, uint32(uid))
	}
	return New(dirs, uids)
}

func splitList(raw string) []string {
	var out []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// locate validates the path as text and returns the allowed directory it lies
// in plus the remainder. It touches nothing but the configured directories.
func (p *Policy) locate(path string) (dir, rel string, err error) {
	switch {
	case !strings.HasPrefix(path, "/"):
		return "", "", refuse("the path must be absolute")
	case len(path) > MaxPath:
		return "", "", refuse("the path is longer than %d bytes", MaxPath)
	case strings.ContainsRune(path, 0):
		return "", "", refuse("the path contains a NUL byte")
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", "", refuse("the path must not contain '..'")
		}
	}
	clean := filepath.Clean(path)
	for _, dir := range p.dirs {
		if rel, ok := below(dir, clean); ok {
			return dir, rel, nil
		}
		// The configured directory may itself be reached through a symlink,
		// such as /var/run.
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			if rel, ok := below(real, clean); ok {
				return dir, rel, nil
			}
		}
	}
	return "", "", errOutside
}

// below compares whole path components, so /run/agents-x is not in /run/agents.
func below(dir, path string) (string, bool) {
	rel, ok := strings.CutPrefix(path, dir+"/")
	return rel, ok && rel != ""
}

// PeerUID returns the user the process at the other end of conn runs as. It
// is only supported on Linux.
func PeerUID(conn *net.UnixConn) (uint32, error) { return peerUID(conn) }

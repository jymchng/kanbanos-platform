package agentsocket

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"unsafe"
)

type netConn = net.UnixConn

// openat2(2), Linux 5.6. The number is the same on every architecture, as is
// O_PATH on the ones Go supports.
const (
	sysOpenat2          = 437
	oPath               = 0x200000
	resolveNoMagicLinks = 0x02
	resolveBeneath      = 0x08
)

type openHow struct{ flags, mode, resolve uint64 }

// Check reports whether path may be used now. It does not connect.
func (p *Policy) Check(path string) error {
	f, err := p.open(path)
	if err != nil {
		return err
	}
	return f.Close()
}

// Dial connects to path after repeating every check. The connection is made
// through the descriptor that was checked, so replacing the file or any
// directory on the way in between has no effect.
func (p *Policy) Dial(ctx context.Context, path string) (net.Conn, error) {
	f, err := p.open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if err != nil {
		switch {
		case errors.Is(err, syscall.ECONNREFUSED):
			return nil, refuse("nothing is listening on the socket")
		case errors.Is(err, syscall.EAGAIN):
			return nil, refuse("the listener's connection queue is full")
		case errors.Is(err, syscall.EACCES):
			return nil, refuse("KanbanOS has no permission to connect to the socket")
		}
		return nil, refuse("cannot connect to the socket")
	}
	conn, ok := c.(*net.UnixConn)
	if !ok {
		_ = c.Close()
		return nil, refuse("cannot connect to the socket")
	}
	uid, err := p.peerUID(conn)
	if err != nil || !p.uids[uid] {
		_ = conn.Close()
		return nil, refuse("the listening process does not run as an allowed user")
	}
	return conn, nil
}

// open resolves path below its allowed directory and returns a descriptor of
// the socket itself. The kernel does the resolution: it refuses any step that
// leaves the directory, so nothing outside is ever looked at.
func (p *Policy) open(path string) (*os.File, error) {
	dir, rel, err := p.locate(path)
	if err != nil {
		return nil, err
	}
	dirFD, err := syscall.Open(dir, oPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, refuse("the allowed socket directory is not available")
	}
	defer func() { _ = syscall.Close(dirFD) }()
	fd, errno := openBeneath(dirFD, rel)
	switch errno {
	case 0:
	case syscall.EXDEV:
		return nil, errOutside
	case syscall.ENOENT, syscall.ENOTDIR:
		return nil, refuse("there is no socket at the path")
	case syscall.ELOOP:
		return nil, refuse("the path has too many symbolic links")
	case syscall.EACCES:
		return nil, refuse("KanbanOS has no permission to reach the path")
	case syscall.ENOSYS, syscall.EPERM:
		return nil, refuse("socket delivery needs the openat2 system call (Linux 5.6 or later)")
	default:
		return nil, refuse("the path cannot be opened")
	}
	f := os.NewFile(uintptr(fd), "agent-socket")
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		_ = f.Close()
		return nil, refuse("the path cannot be inspected")
	}
	switch {
	case st.Mode&syscall.S_IFMT != syscall.S_IFSOCK:
		err = refuse("the path is not a socket")
	case !p.uids[st.Uid]:
		err = refuse("the socket is not owned by an allowed user")
	case st.Nlink != 1:
		// A hard link could bring a socket from elsewhere into the directory.
		err = refuse("the socket has more than one name")
	default:
		return f, nil
	}
	_ = f.Close()
	return nil, err
}

func openBeneath(dirFD int, rel string) (int, syscall.Errno) {
	name, err := syscall.BytePtrFromString(rel)
	if err != nil {
		return -1, syscall.EINVAL
	}
	how := openHow{flags: oPath | syscall.O_CLOEXEC, resolve: resolveBeneath | resolveNoMagicLinks}
	errno := syscall.EAGAIN
	// EAGAIN means a rename raced with the resolution; EINTR a signal.
	for range 8 {
		var fd uintptr
		fd, _, errno = syscall.Syscall6(sysOpenat2, uintptr(dirFD), uintptr(unsafe.Pointer(name)),
			uintptr(unsafe.Pointer(&how)), unsafe.Sizeof(how), 0, 0)
		if errno == 0 {
			return int(fd), 0
		}
		if errno != syscall.EAGAIN && errno != syscall.EINTR {
			break
		}
	}
	return -1, errno
}

func peerUID(conn *netConn) (uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return cred.Uid, nil
}

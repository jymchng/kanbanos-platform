//go:build !linux

package agentsocket

import (
	"context"
	"errors"
	"net"
)

type netConn = net.UnixConn

var errUnsupported = &Error{Reason: "socket delivery is only supported on Linux"}

// Check always refuses: the safe path resolution needs Linux.
func (p *Policy) Check(path string) error {
	if _, _, err := p.locate(path); err != nil {
		return err
	}
	return errUnsupported
}

// Dial always refuses: the safe path resolution needs Linux.
func (p *Policy) Dial(_ context.Context, path string) (net.Conn, error) {
	return nil, p.Check(path)
}

func peerUID(*netConn) (uint32, error) { return 0, errors.ErrUnsupported }

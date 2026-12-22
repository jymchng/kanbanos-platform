//go:build !linux

package bridge

import (
	"errors"
	"net"
)

// peerUID is not implemented outside Linux; the bridge refuses every local
// connection there rather than trusting an unverified one.
func peerUID(nc net.Conn) (uint32, error) {
	return 0, errors.New("peer credentials are not supported on this platform")
}

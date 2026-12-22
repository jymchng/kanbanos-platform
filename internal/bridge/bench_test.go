package bridge

import (
	"fmt"
	"testing"
)

// BenchmarkSendRoundTrip compares a message round trip over the direct path
// (two bridges on one host) with the relayed path (bridges on different hosts),
// including the receive and the acknowledgement.
func BenchmarkSendRoundTrip(b *testing.B) {
	for _, tc := range []struct{ name, hostA, hostB string }{
		{"direct", "host-1", "host-1"},
		{"relay", "host-a", "host-b"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// One fake and one pair of bridges per sub-benchmark run: the
			// harness may call this function more than once.
			f := newFake(b)
			aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
			bobID := f.identityID(bobToken)
			a := startBridge(b, f, aliceToken, tc.hostA, "a")
			peer := startBridge(b, f, bobToken, tc.hostB, "b")
			defer a.stop(b)
			defer peer.stop(b)
			ca := dialBridge(b, a.socket)
			cb := dialBridge(b, peer.socket)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				answer := sendMessage(b, ca, Target{IdentityID: bobID}, fmt.Sprintf("%s-%d", tc.name, i))
				if path := resultPath(b, answer); path != tc.name {
					b.Fatalf("send %d went by %q, want %q", i, path, tc.name)
				}
				page := receiveUntil(b, cb, 1)
				call(b, cb, Frame{Op: OpAck, MessageID: page.Messages[0].Msg.ID})
			}
		})
	}
}

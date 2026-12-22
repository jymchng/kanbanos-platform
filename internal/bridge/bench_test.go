package bridge

import "testing"

// BenchmarkSendRoundTrip compares a message round trip over the direct path
// (two bridges on one host) with the relayed path (bridges on different hosts),
// including the receive and the acknowledgement.
func BenchmarkSendRoundTrip(b *testing.B) {
	for _, tc := range []struct{ name, hostA, hostB string }{
		{"direct", "host-1", "host-1"},
		{"relay", "host-a", "host-b"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			p := newPair(b, tc.hostA, tc.hostB)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				out := sendTo(b, p.ca, p.bobID)
				if out.Path != tc.name {
					b.Fatalf("send %d went by %q, want %q", i, out.Path, tc.name)
				}
				page := receiveUntil(b, p.cb, 1)
				call(b, p.cb, Frame{Op: OpAck, MessageID: page.Messages[0].Msg.ID})
			}
		})
	}
}

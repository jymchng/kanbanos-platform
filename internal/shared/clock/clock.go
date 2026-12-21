// Package clock centralizes time retrieval so tests can inject deterministic time.
package clock

import "time"

// NowFunc returns the current time. It is a package variable to allow tests
// to substitute a deterministic clock; production code must not hold other
// global mutable state.
var NowFunc = time.Now

// Now returns the current time.
func Now() time.Time { return NowFunc().UTC() }

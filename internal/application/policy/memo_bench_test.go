package policy_test

import (
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

// The two benchmarks differ only in the request memo: without it every check
// reloads memberships, rules and roles (the behavior before KOS-IMP-35), with
// it they are loaded once per request.
func BenchmarkAuthorizeMemoized(b *testing.B) {
	repo := newCountingRepo()
	svc := apppolicy.NewService(repo)
	ctx := apppolicy.WithRequestMemo(humanCtx("u1"))
	b.ReportAllocs()
	for b.Loop() {
		if dec := svc.Authorize(ctx, dpolicy.ActionView, "task", taskResource()); !dec.Allowed {
			b.Fatal(dec.Reason)
		}
	}
}

func BenchmarkAuthorizeWithoutMemo(b *testing.B) {
	repo := newCountingRepo()
	svc := apppolicy.NewService(repo)
	ctx := humanCtx("u1")
	b.ReportAllocs()
	for b.Loop() {
		if dec := svc.Authorize(ctx, dpolicy.ActionView, "task", taskResource()); !dec.Allowed {
			b.Fatal(dec.Reason)
		}
	}
}

package policy

import (
	"context"
	"strings"
	"sync"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

type memoKey struct{}

// requestMemo holds the policy rows already loaded for one request. The lock
// is held while loading so concurrent checks share a single query.
type requestMemo struct {
	mu          sync.Mutex
	memberships map[string][]MembershipRow
	rules       map[string][]dpolicy.Rule
	roles       map[string][]dpolicy.Role
	places      map[string][]Placement
	below       map[string][][]string
	limits      map[string][]bool
}

// WithRequestMemo returns a context in which every authorization check shares
// the memberships, rules, roles and placements loaded by the first one. Transports install
// it once per request, so a revocation applies from the next request on. Code
// that serves one request for a long time (streams, long polls) must derive a
// new memo for each round, or it would keep using revoked permissions.
func WithRequestMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, memoKey{}, &requestMemo{
		memberships: map[string][]MembershipRow{},
		rules:       map[string][]dpolicy.Rule{},
		roles:       map[string][]dpolicy.Role{},
		places:      map[string][]Placement{},
		below:       map[string][][]string{},
		limits:      map[string][]bool{},
	})
}

// memoRepository answers repeated reads from the request memo. Without a memo
// in the context every call reaches the repository. Errors are not kept.
type memoRepository struct{ Repository }

func memoized[T any](ctx context.Context, values func(*requestMemo) map[string][]T, key string, load func() ([]T, error)) ([]T, error) {
	memo, ok := ctx.Value(memoKey{}).(*requestMemo)
	if !ok {
		return load()
	}
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if v, ok := values(memo)[key]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	values(memo)[key] = v
	return v, nil
}

func (r memoRepository) MembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]MembershipRow, error) {
	return memoized(ctx, func(m *requestMemo) map[string][]MembershipRow { return m.memberships },
		tenantID+"\x00"+identityID, func() ([]MembershipRow, error) {
			return r.Repository.MembershipsForIdentity(ctx, tenantID, identityID)
		})
}

func (r memoRepository) ListRules(ctx context.Context, tenantID string) ([]dpolicy.Rule, error) {
	return memoized(ctx, func(m *requestMemo) map[string][]dpolicy.Rule { return m.rules },
		tenantID, func() ([]dpolicy.Rule, error) { return r.Repository.ListRules(ctx, tenantID) })
}

func (r memoRepository) RolesByKeys(ctx context.Context, tenantID string, keys []string) ([]dpolicy.Role, error) {
	return memoized(ctx, func(m *requestMemo) map[string][]dpolicy.Role { return m.roles },
		tenantID+"\x00"+strings.Join(keys, "\x00"), func() ([]dpolicy.Role, error) {
			return r.Repository.RolesByKeys(ctx, tenantID, keys)
		})
}

func (r memoRepository) Placement(ctx context.Context, tenantID string, ref PlaceRef) (Placement, error) {
	places, err := memoized(ctx, func(m *requestMemo) map[string][]Placement { return m.places },
		strings.Join([]string{tenantID, ref.TaskID, ref.NodeID, ref.BoardID}, "\x00"), func() ([]Placement, error) {
			at, err := r.Repository.Placement(ctx, tenantID, ref)
			return []Placement{at}, err
		})
	if err != nil {
		return Placement{}, err
	}
	return places[0], nil
}

func (r memoRepository) LimitsReading(ctx context.Context, tenantID string) (bool, error) {
	limited, err := memoized(ctx, func(m *requestMemo) map[string][]bool { return m.limits }, tenantID, func() ([]bool, error) {
		on, err := r.Repository.LimitsReading(ctx, tenantID)
		return []bool{on}, err
	})
	if err != nil {
		return false, err
	}
	return limited[0], nil
}

func (r memoRepository) NodesAndBoardsBelow(ctx context.Context, tenantID string, nodeIDs []string) (nodes, boards []string, err error) {
	below, err := memoized(ctx, func(m *requestMemo) map[string][][]string { return m.below },
		tenantID+"\x00"+strings.Join(nodeIDs, "\x00"), func() ([][]string, error) {
			nodes, boards, err := r.Repository.NodesAndBoardsBelow(ctx, tenantID, nodeIDs)
			return [][]string{nodes, boards}, err
		})
	if err != nil {
		return nil, nil, err
	}
	return below[0], below[1], nil
}

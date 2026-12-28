package agentevents

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"sync"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

// PushTarget is a subscription this worker holds the lease of.
type PushTarget struct {
	SubscriptionID string
	TenantID       string
	IdentityID     string
	IdentityType   string
	Path           string
	Generation     int64
	Failures       int
}

// PendingPush is a delivery with what is needed to authorize it. TaskID or
// BoardID is set when the event concerns a task or a board; Task and
// BoardWorkspace are nil when that object no longer exists.
type PendingPush struct {
	Delivery       devent.Delivery
	TaskID         string
	Task           *PushTask
	BoardID        string
	BoardWorkspace *string
}

// PushTask holds the policy attributes of an event's task.
type PushTask struct {
	NodeID, BoardID              *string
	AssigneeIDs                  []string
	CreatorID, StateKey, TypeKey string
	WorkspaceID                  string
}

// PushRelease records how a connection ended.
type PushRelease struct {
	State     string
	LastError string
	Failures  int
	// RetryAfter delays the next attempt by any worker.
	RetryAfter time.Duration
}

// PushStore persists leases, connection state and acknowledgements. All
// methods taking an owner act only while that owner holds the lease.
type PushStore interface {
	// ClaimPushTargets leases up to limit subscriptions that are due.
	ClaimPushTargets(ctx context.Context, owner string, ttl time.Duration, limit int) ([]PushTarget, error)
	// PushAllowed reports whether the target may still be sent to: same
	// generation, active, unexpired, owner identity active, lease held.
	PushAllowed(ctx context.Context, t PushTarget, owner string) (bool, error)
	RenewPushLease(ctx context.Context, t PushTarget, owner string, ttl time.Duration) error
	MarkPushConnected(ctx context.Context, t PushTarget, owner string) error
	ReleasePushLease(ctx context.Context, t PushTarget, owner string, end PushRelease) error
	// PendingPushes returns unacknowledged deliveries in sequence order,
	// leaving out the given delivery ids and what the scope does not cover.
	PendingPushes(ctx context.Context, t PushTarget, scope dpolicy.ReadScope, exclude []string, limit int) ([]PendingPush, error)
	AckDelivery(ctx context.Context, tenantID, identityID, deliveryID string, scope dpolicy.ReadScope) (*devent.Delivery, error)
}

// PushWakes subscribes to notifications whose payload is a subscription id.
type PushWakes func(match func(subscriptionID string) bool) (wake <-chan struct{}, unsubscribe func())

// PusherOptions tunes the pusher; zero values mean the defaults.
type PusherOptions struct {
	MaxConnections   int           // 64
	Window           int           // 32 unacknowledged events per connection
	PollInterval     time.Duration // 2s, covers lost notifications
	LeaseTTL         time.Duration // 15s
	HandshakeTimeout time.Duration // 5s
	WriteTimeout     time.Duration // 5s
	PingInterval     time.Duration // 15s; silence for three of them ends a connection
	MinBackoff       time.Duration // 250ms
	MaxBackoff       time.Duration // 30s
	RecheckWithheld  time.Duration // 5m
}

func (o *PusherOptions) setDefaults() {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	if o.MaxConnections <= 0 {
		o.MaxConnections = 64
	}
	if o.Window <= 0 {
		o.Window = 32
	}
	def(&o.PollInterval, 2*time.Second)
	def(&o.LeaseTTL, 15*time.Second)
	def(&o.HandshakeTimeout, 5*time.Second)
	def(&o.WriteTimeout, 5*time.Second)
	def(&o.PingInterval, 15*time.Second)
	def(&o.MinBackoff, 250*time.Millisecond)
	def(&o.MaxBackoff, 30*time.Second)
	def(&o.RecheckWithheld, 5*time.Minute)
}

const (
	// pushDatabaseSlots bounds the pusher's share of the connection pool, so
	// that it cannot hold up the outbox.
	pushDatabaseSlots   = 6
	pushDatabaseTimeout = 10 * time.Second
	// sendFreshness is how long a permission check covers further sends when
	// the listener reads slowly.
	sendFreshness = 200 * time.Millisecond
	// maxNoise is how many frames without effect a listener may send per ping
	// interval.
	maxNoise = 100
	// healthyAfter is how long a connection must last to reset the backoff
	// when nothing was acknowledged on it.
	healthyAfter = 30 * time.Second
	// maxWithheld bounds the ids remembered as not visible to the subscriber.
	maxWithheld = 2 * MaxDeliveriesPerSubscription
)

// Pusher sends the deliveries of socket subscriptions to their listeners. Each
// connection has its own goroutine and none of them holds a transaction or a
// database connection while it waits for a listener.
type Pusher struct {
	store    PushStore
	enforcer Enforcer
	dial     func(ctx context.Context, path string) (net.Conn, error)
	master   string
	wakes    PushWakes
	logger   *slog.Logger
	opts     PusherOptions
	owner    string

	dbSlots chan struct{}
	signal  chan struct{}

	mu      sync.Mutex
	running map[string]bool
}

// NewPusher constructs a pusher. dial must enforce the socket policy itself;
// master is the secret that handshake secrets are derived from.
func NewPusher(store PushStore, enforcer Enforcer, dial func(ctx context.Context, path string) (net.Conn, error),
	master string, wakes PushWakes, logger *slog.Logger, opts PusherOptions) *Pusher {
	opts.setDefaults()
	return &Pusher{
		store: store, enforcer: enforcer, dial: dial, master: master, wakes: wakes,
		logger: logger, opts: opts, owner: id.NewID(),
		dbSlots: make(chan struct{}, pushDatabaseSlots),
		signal:  make(chan struct{}, 1), running: map[string]bool{},
	}
}

// Run leases and serves subscriptions until ctx is cancelled, then waits for
// every connection to end and its lease to be released.
func (p *Pusher) Run(ctx context.Context) {
	var sessions sync.WaitGroup
	defer sessions.Wait()
	// Running sessions listen for their own subscription.
	wake, unsubscribe := p.wakes(func(subscriptionID string) bool { return !p.isRunning(subscriptionID) })
	defer unsubscribe()
	poll := time.NewTicker(p.opts.PollInterval)
	defer poll.Stop()
	for {
		p.claim(ctx, &sessions)
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-p.signal:
		case <-poll.C:
		}
	}
}

func (p *Pusher) claim(ctx context.Context, sessions *sync.WaitGroup) {
	p.mu.Lock()
	free := p.opts.MaxConnections - len(p.running)
	p.mu.Unlock()
	if free <= 0 || ctx.Err() != nil {
		return
	}
	var targets []PushTarget
	err := p.database(ctx, func(ctx context.Context) (err error) {
		targets, err = p.store.ClaimPushTargets(ctx, p.owner, p.opts.LeaseTTL, free)
		return err
	})
	if err != nil {
		if ctx.Err() == nil {
			p.logger.Error("claiming socket subscriptions failed", "error", err)
		}
		return
	}
	for _, t := range targets {
		p.mu.Lock()
		p.running[t.SubscriptionID] = true
		p.mu.Unlock()
		sessions.Add(1)
		go func() {
			defer sessions.Done()
			p.serve(ctx, t)
		}()
	}
}

func (p *Pusher) isRunning(subscriptionID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running[subscriptionID]
}

func (p *Pusher) wakeUp() {
	select {
	case p.signal <- struct{}{}:
	default:
	}
}

// database runs fn within the pusher's share of the connection pool.
func (p *Pusher) database(ctx context.Context, fn func(ctx context.Context) error) error {
	select {
	case p.dbSlots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.dbSlots }()
	ctx, cancel := context.WithTimeout(ctx, pushDatabaseTimeout)
	defer cancel()
	return fn(ctx)
}

// errPushStopped ends a connection because the subscription may not be sent to
// any more. It is not a failure.
var errPushStopped = errors.New("subscription stopped")

func (p *Pusher) serve(ctx context.Context, t PushTarget) {
	log := p.logger.With("subscription", t.SubscriptionID)
	s := &pushSession{p: p, t: t, inflight: map[string]bool{}, withheld: map[string]bool{}, started: time.Now()}
	err := s.run(ctx)

	end := PushRelease{State: devent.DeliveryPending, Failures: t.Failures}
	switch {
	case ctx.Err() != nil:
		// Shutting down: another worker may connect at once.
	case errors.Is(err, errPushStopped):
		end.State = devent.DeliveryStopped
	default:
		if s.acked || (s.connected && time.Since(s.started) > healthyAfter) {
			end.Failures = 0
		}
		end.Failures++
		end.State = devent.DeliveryRetrying
		end.LastError = pushErrorText(err)
		end.RetryAfter = p.backoff(end.Failures)
		log.Info("socket push interrupted", "reason", end.LastError, "error", err, "retry_in", end.RetryAfter.String())
	}
	// The lease must be released even while shutting down.
	if err := p.database(context.WithoutCancel(ctx), func(ctx context.Context) error {
		return p.store.ReleasePushLease(ctx, t, p.owner, end)
	}); err != nil {
		log.Error("releasing a socket subscription failed", "error", err)
	}
	p.mu.Lock()
	delete(p.running, t.SubscriptionID)
	p.mu.Unlock()
	if end.RetryAfter > 0 {
		time.AfterFunc(end.RetryAfter, p.wakeUp)
	}
	p.wakeUp()
}

// backoff doubles per failure up to the cap and is spread over its upper half.
func (p *Pusher) backoff(failures int) time.Duration {
	d := p.opts.MaxBackoff
	if shift := failures - 1; shift < 20 {
		d = min(d, p.opts.MinBackoff<<shift)
	}
	return d/2 + rand.N(d/2+1)
}

// pushErrorText is what the subscriber sees as last_error. Details that did
// not originate from the policy or the protocol are left to the log.
func pushErrorText(err error) string {
	var refused *agentsocket.Error
	var netErr net.Error
	switch {
	case errors.As(err, &refused):
		return refused.Reason
	case errors.Is(err, udswire.ErrHandshake):
		return "handshake failed: the listener did not prove that it knows the subscription's secret"
	case errors.Is(err, udswire.ErrFrameTooLarge), errors.Is(err, udswire.ErrMalformed), errors.Is(err, udswire.ErrVersion),
		errors.Is(err, errListenerNoise), errors.Is(err, errListenerError):
		return err.Error()
	case errors.Is(err, errPushDatabase):
		return "internal error"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "the listener stopped responding"
	default:
		return "the listener closed the connection"
	}
}

var (
	errPushDatabase  = errors.New("database")
	errListenerNoise = errors.New("the listener sent too many unexpected frames")
	errListenerError = errors.New("the listener reported an error")
)

// pushSession is one connection to one listener.
type pushSession struct {
	p    *Pusher
	t    PushTarget
	conn *udswire.Conn

	// inflight holds the ids sent but not acknowledged on this connection.
	inflight map[string]bool
	// withheld holds the ids the subscriber may not see at present.
	withheld      map[string]bool
	withheldSince time.Time

	started   time.Time
	renewed   time.Time
	connected bool
	acked     bool
	more      bool
	noise     int
}

func (s *pushSession) database(ctx context.Context, fn func(ctx context.Context) error) error {
	if err := s.p.database(ctx, fn); err != nil {
		return errors.Join(errPushDatabase, err)
	}
	return nil
}

func (s *pushSession) run(ctx context.Context) error {
	opts := s.p.opts
	s.renewed = time.Now() // the claim has just set the lease
	dialCtx, cancel := context.WithTimeout(ctx, opts.HandshakeTimeout)
	nc, err := s.p.dial(dialCtx, s.t.Path)
	cancel()
	if err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	defer func() { _ = nc.Close() }()
	defer context.AfterFunc(ctx, func() { _ = nc.Close() })()

	s.conn = udswire.NewConn(nc)
	secret := udswire.DeriveSecret(s.p.master, udswire.ChannelEvents, s.t.SubscriptionID, s.t.Generation)
	if err := udswire.Initiate(s.conn, udswire.ChannelEvents, s.t.SubscriptionID, secret, opts.HandshakeTimeout); err != nil {
		return err
	}
	s.connected = true
	if err := s.database(ctx, func(ctx context.Context) error {
		return s.p.store.MarkPushConnected(ctx, s.t, s.p.owner)
	}); err != nil {
		return err
	}

	// Subscribe before the first read, so no delivery slips in between.
	wake, unsubscribe := s.p.wakes(func(subscriptionID string) bool { return subscriptionID == s.t.SubscriptionID })
	defer unsubscribe()

	// frames is unbuffered: a listener is read only as fast as its frames are
	// handled, and an error is seen after every frame before it.
	frames, readErr := make(chan udswire.Frame), make(chan error, 1)
	go func() {
		for {
			_ = nc.SetReadDeadline(time.Now().Add(3 * opts.PingInterval))
			f, err := s.conn.Read(udswire.MaxControlFrame)
			if err != nil {
				readErr <- err
				return
			}
			select {
			case frames <- f:
			case <-done:
				return
			}
		}
	}()

	poll := time.NewTicker(opts.PollInterval)
	defer poll.Stop()
	ping := time.NewTicker(opts.PingInterval)
	defer ping.Stop()
	fetch := true
	for {
		if fetch {
			if err := s.push(ctx); err != nil {
				if errors.Is(err, errPushStopped) {
					_ = s.conn.Write(udswire.Frame{Type: udswire.TypeError, Code: udswire.CodeStopped}, time.Second)
				}
				return err
			}
		}
		fetch = false
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
			fetch = true
		case <-poll.C:
			fetch = true
		case <-ping.C:
			s.noise = 0
			if err := s.conn.Write(udswire.Frame{Type: udswire.TypePing}, opts.WriteTimeout); err != nil {
				return err
			}
		case f := <-frames:
			progress, err := s.handle(ctx, f)
			if err != nil {
				return err
			}
			fetch = progress && s.more
		case err := <-readErr:
			return err
		}
	}
}

// handle processes one frame from the listener and reports whether it freed
// room in the window.
func (s *pushSession) handle(ctx context.Context, f udswire.Frame) (bool, error) {
	if f.Type == udswire.TypeAck && s.inflight[f.ID] {
		err := s.database(ctx, func(ctx context.Context) error {
			// It has been sent, so it counts even if the card is hidden by now.
			_, err := s.p.store.AckDelivery(ctx, s.t.TenantID, s.t.IdentityID, f.ID, dpolicy.ReadScope{All: true})
			if apperrors.Is(err, apperrors.CodeNotFound) {
				return nil // pruned in the meantime
			}
			return err
		})
		if err != nil {
			return false, err
		}
		delete(s.inflight, f.ID)
		s.acked = true
		return true, nil
	}
	if s.noise++; s.noise > maxNoise {
		return false, errListenerNoise
	}
	switch f.Type {
	case udswire.TypeAck, udswire.TypePong: // a repeated ack is harmless
		return false, nil
	case udswire.TypePing:
		return false, s.conn.Write(udswire.Frame{Type: udswire.TypePong}, s.p.opts.WriteTimeout)
	case udswire.TypeError:
		return false, errListenerError
	default:
		return false, udswire.ErrMalformed
	}
}

// push sends pending deliveries until the window is full or none are left. It
// always confirms that the subscription may still be sent to, immediately
// before sending.
func (s *pushSession) push(ctx context.Context) error {
	for {
		room := s.p.opts.Window - len(s.inflight)
		s.more = room == 0
		var visible []PendingPush
		fetched := 0
		err := s.database(ctx, func(ctx context.Context) error {
			if time.Since(s.renewed) > s.p.opts.LeaseTTL/3 {
				if err := s.p.store.RenewPushLease(ctx, s.t, s.p.owner, s.p.opts.LeaseTTL); err != nil {
					return err
				}
				s.renewed = time.Now()
			}
			if room > 0 {
				reader, err := s.asSubscriber(ctx)
				if err != nil {
					return err
				}
				scope, err := s.p.enforcer.ReadScope(reader, s.t.TenantID)
				if err != nil {
					return err
				}
				items, err := s.p.store.PendingPushes(ctx, s.t, scope, s.excluded(), room)
				if err != nil {
					return err
				}
				fetched = len(items)
				if visible, err = s.authorize(reader, items); err != nil {
					return err
				}
			}
			allowed, err := s.p.store.PushAllowed(ctx, s.t, s.p.owner)
			if err == nil && !allowed {
				return errPushStopped
			}
			return err
		})
		if err != nil || room == 0 {
			return err
		}
		checked := time.Now()
		sent := 0
		for _, item := range visible {
			if time.Since(checked) > sendFreshness {
				break // a slow listener: check again before the next event
			}
			if err := s.send(item.Delivery); err != nil {
				return err
			}
			sent++
		}
		if sent == len(visible) && fetched < room {
			return nil
		}
	}
}

// excluded lists the deliveries not to fetch again on this connection.
func (s *pushSession) excluded() []string {
	// Look at withheld events again now and then: the permission may be back.
	if len(s.withheld) > maxWithheld || time.Since(s.withheldSince) > s.p.opts.RecheckWithheld {
		clear(s.withheld)
		s.withheldSince = time.Now()
	}
	out := make([]string, 0, len(s.inflight)+len(s.withheld))
	for deliveryID := range s.inflight {
		out = append(out, deliveryID)
	}
	for deliveryID := range s.withheld {
		out = append(out, deliveryID)
	}
	return out
}

func (s *pushSession) send(d devent.Delivery) error {
	frame := udswire.Frame{Type: udswire.TypeEvent, ID: d.ID}
	var err error
	if frame.Event, err = json.Marshal(d); err != nil {
		return err
	}
	err = s.conn.Write(frame, s.p.opts.WriteTimeout)
	if errors.Is(err, udswire.ErrFrameTooLarge) {
		d.Payload = nil
		frame.PayloadOmitted = true
		if frame.Event, err = json.Marshal(d); err != nil {
			return err
		}
		err = s.conn.Write(frame, s.p.opts.WriteTimeout)
	}
	if err != nil {
		return err
	}
	s.inflight[d.ID] = true
	return nil
}

// asSubscriber returns a context for asking what the subscriber may see now.
// The worker has no identity of its own, and a context without one would count
// as the trusted system.
func (s *pushSession) asSubscriber(ctx context.Context) (context.Context, error) {
	if s.t.IdentityID == "" || s.t.IdentityType == string(appctx.ActorSystem) {
		return nil, errPushStopped
	}
	return appctx.WithIdentity(apppolicy.WithRequestMemo(ctx), appctx.IdentityContext{
		ID: s.t.IdentityID, TenantID: s.t.TenantID, Type: appctx.ActorType(s.t.IdentityType),
	}), nil
}

// authorize returns the items the subscriber may view now and remembers the
// others as withheld. ctx comes from asSubscriber.
func (s *pushSession) authorize(ctx context.Context, items []PendingPush) ([]PendingPush, error) {
	may := func(res dpolicy.Resource) (bool, error) {
		res.TenantID = s.t.TenantID
		dec := s.p.enforcer.Authorize(ctx, dpolicy.ActionView, res.Type, res)
		return dec.Allowed, dec.Err
	}
	// The same permission polling needs. Losing it withholds everything.
	reads, err := may(dpolicy.Resource{Type: ResourceType, AnyMembership: true})
	if err != nil {
		return nil, err
	}
	decided := map[string]bool{}
	var out []PendingPush
	for _, item := range items {
		res, ok := item.resource()
		if ok = ok && reads; ok {
			key := res.Type + "\x00" + res.ID
			var known bool
			if ok, known = decided[key]; !known {
				if ok, err = may(res); err != nil {
					return nil, err
				}
				decided[key] = ok
			}
		}
		if ok {
			out = append(out, item)
		} else {
			s.withheld[item.Delivery.ID] = true
		}
	}
	return out, nil
}

// resource is what a subscriber must be able to view to receive the event: its
// task, else its board, else the tenant-level object. It reports false when
// the task or board does not exist (any more).
func (i PendingPush) resource() (dpolicy.Resource, bool) {
	switch {
	case i.TaskID != "":
		if i.Task == nil {
			return dpolicy.Resource{}, false
		}
		return dpolicy.Resource{
			Type: "task", ID: i.TaskID, NodeID: i.Task.NodeID, BoardID: i.Task.BoardID,
			Attributes: map[string]any{
				"assignee_ids": i.Task.AssigneeIDs,
				"creator_id":   i.Task.CreatorID,
				"state_key":    i.Task.StateKey,
				"type_key":     i.Task.TypeKey,
				"workspace_id": i.Task.WorkspaceID,
			},
			AnyMembership: true, // as for the task itself: it may be outside any board or node
		}, true
	case i.BoardID != "":
		if i.BoardWorkspace == nil {
			return dpolicy.Resource{}, false
		}
		return dpolicy.Resource{Type: "board", ID: i.BoardID, BoardID: &i.BoardID,
			Attributes: map[string]any{"workspace_id": *i.BoardWorkspace}}, true
	default:
		return dpolicy.Resource{Type: i.Delivery.AggregateType, ID: i.Delivery.AggregateID}, true
	}
}

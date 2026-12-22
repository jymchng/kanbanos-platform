package postgres

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// AgentMessagesChannel is notified with the recipient's identity id, inside
// the transaction that stores a message for it.
const AgentMessagesChannel = "kanbanos_agent_messages"

// AgentMessageWakeups returns wake-ups for new messages of one identity. The
// listener must have been created with AgentMessagesChannel.
func (l *Listener) AgentMessageWakeups(identityID string) (<-chan struct{}, func()) {
	sub := l.Subscribe(AgentMessagesChannel, func(payload string) bool { return payload == identityID })
	return sub.C(), sub.Close
}

// AgentMessageRepo implements application/agentmsg.Repository.
type AgentMessageRepo struct {
	store *Store
}

var _ appagentmsg.Repository = (*AgentMessageRepo)(nil)

func NewAgentMessageRepo(store *Store) *AgentMessageRepo { return &AgentMessageRepo{store: store} }

const endpointSelect = `SELECT e.id, e.tenant_id, e.identity_id, i.type, i.username, i.display_name, e.kind, e.address,
	       e.host_id, e.session_label, e.capabilities, e.created_at, e.renewed_at, e.expires_at
	FROM agent_endpoints e
	JOIN identities i ON i.id = e.identity_id AND i.status = 'active'
	WHERE e.expires_at > clock_timestamp()`

func scanEndpoint(row pgxRow) (*dmsg.Endpoint, error) {
	var e dmsg.Endpoint
	if err := row.Scan(&e.ID, &e.TenantID, &e.IdentityID, &e.IdentityType, &e.Username, &e.DisplayName, &e.Kind,
		&e.Address, &e.HostID, &e.SessionLabel, &e.Capabilities, &e.CreatedAt, &e.RenewedAt, &e.ExpiresAt); err != nil {
		return nil, wrapQuery(err, "endpoint")
	}
	return &e, nil
}

// lockRegistrations serializes one identity's registrations until the end of
// the transaction, so counting them against a maximum is exact.
func (r *AgentMessageRepo) lockRegistrations(ctx context.Context, identityID string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('agent_registrations:' || $1::text, 0))`, identityID)
	return wrapQuery(err, "lock registrations")
}

func (r *AgentMessageRepo) UpsertEndpoint(ctx context.Context, e *dmsg.Endpoint, lease time.Duration, maxLive int) (*dmsg.Endpoint, error) {
	var out *dmsg.Endpoint
	err := r.store.InTx(ctx, func(ctx context.Context) error {
		if err := r.lockRegistrations(ctx, e.IdentityID); err != nil {
			return err
		}
		db := r.store.db(ctx)
		var endpointID string
		if err := db.QueryRow(ctx, `
			INSERT INTO agent_endpoints (id, tenant_id, identity_id, kind, address, host_id, session_label, capabilities, renewed_at, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8, clock_timestamp(), clock_timestamp() + make_interval(secs => $9))
			ON CONFLICT (tenant_id, identity_id, kind, host_id, session_label) DO UPDATE
			SET address = excluded.address, capabilities = excluded.capabilities,
			    renewed_at = excluded.renewed_at, expires_at = excluded.expires_at
			RETURNING id`,
			e.ID, e.TenantID, e.IdentityID, string(e.Kind), e.Address, e.HostID, e.SessionLabel, e.Capabilities,
			lease.Seconds()).Scan(&endpointID); err != nil {
			return wrapQuery(err, "publish endpoint")
		}
		var live int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_endpoints
			WHERE tenant_id=$1 AND identity_id=$2 AND expires_at > clock_timestamp()`, e.TenantID, e.IdentityID).Scan(&live); err != nil {
			return wrapQuery(err, "count endpoints")
		}
		if live > maxLive {
			return apperrors.Conflict("an identity can have at most %d live endpoints", maxLive)
		}
		var err error
		out, err = r.GetLiveEndpoint(ctx, e.TenantID, endpointID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *AgentMessageRepo) ListEndpoints(ctx context.Context, tenantID string, f dmsg.EndpointFilter, page pagination.PageRequest) ([]dmsg.Endpoint, int64, error) {
	where := ` AND e.tenant_id=$1`
	args := []any{tenantID}
	add := func(condition string, v any) {
		args = append(args, v)
		where += ` AND ` + condition + itoaArg(len(args))
	}
	if f.IdentityID != "" {
		add(`e.identity_id=$`, f.IdentityID)
	}
	if f.Username != "" {
		add(`i.username=$`, f.Username)
	}
	if f.HostID != "" {
		add(`e.host_id=$`, f.HostID)
	}
	if f.Capability != "" {
		add(`e.capabilities @> $`, []string{f.Capability})
	}
	if f.Kind != "" {
		add(`e.kind=$`, string(f.Kind))
	}
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM (`+endpointSelect+where+`) live`, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count endpoints")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, endpointSelect+where+
		` ORDER BY e.created_at, e.id LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list endpoints")
	}
	defer rows.Close()
	out := []dmsg.Endpoint{}
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *e)
	}
	return out, total, wrapQuery(rows.Err(), "list endpoints")
}

func (r *AgentMessageRepo) GetLiveEndpoint(ctx context.Context, tenantID, endpointID string) (*dmsg.Endpoint, error) {
	return scanEndpoint(r.store.db(ctx).QueryRow(ctx, endpointSelect+` AND e.tenant_id=$1 AND e.id=$2`, tenantID, endpointID))
}

func (r *AgentMessageRepo) DeleteEndpoint(ctx context.Context, tenantID, identityID, endpointID string) error {
	tag, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM agent_endpoints WHERE tenant_id=$1 AND identity_id=$2 AND id=$3`, tenantID, identityID, endpointID)
	if err != nil {
		return wrapQuery(err, "withdraw endpoint")
	}
	if tag.RowsAffected() == 0 {
		return errNotFound("endpoint")
	}
	return nil
}

func (r *AgentMessageRepo) SubscribeTopic(ctx context.Context, tenantID, identityID, topic string, maxTopics int) (*dmsg.TopicSubscription, error) {
	sub := &dmsg.TopicSubscription{Topic: topic}
	err := r.store.InTx(ctx, func(ctx context.Context) error {
		if err := r.lockRegistrations(ctx, identityID); err != nil {
			return err
		}
		db := r.store.db(ctx)
		if err := db.QueryRow(ctx, `
			INSERT INTO agent_topic_subscriptions (tenant_id, topic, identity_id) VALUES ($1,$2,$3)
			ON CONFLICT (tenant_id, topic, identity_id) DO UPDATE SET topic = excluded.topic
			RETURNING created_at`, tenantID, topic, identityID).Scan(&sub.CreatedAt); err != nil {
			return wrapQuery(err, "subscribe to topic")
		}
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_topic_subscriptions WHERE tenant_id=$1 AND identity_id=$2`,
			tenantID, identityID).Scan(&n); err != nil {
			return wrapQuery(err, "count topics")
		}
		if n > maxTopics {
			return apperrors.Conflict("an identity can subscribe to at most %d topics", maxTopics)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sub, nil
}

func (r *AgentMessageRepo) UnsubscribeTopic(ctx context.Context, tenantID, identityID, topic string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM agent_topic_subscriptions WHERE tenant_id=$1 AND identity_id=$2 AND topic=$3`, tenantID, identityID, topic)
	return wrapQuery(err, "unsubscribe from topic")
}

func (r *AgentMessageRepo) ListTopics(ctx context.Context, tenantID, identityID string) ([]dmsg.TopicSubscription, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT topic, created_at FROM agent_topic_subscriptions WHERE tenant_id=$1 AND identity_id=$2 ORDER BY topic`, tenantID, identityID)
	if err != nil {
		return nil, wrapQuery(err, "list topics")
	}
	defer rows.Close()
	out := []dmsg.TopicSubscription{}
	for rows.Next() {
		var t dmsg.TopicSubscription
		if err := rows.Scan(&t.Topic, &t.CreatedAt); err != nil {
			return nil, wrapQuery(err, "topic")
		}
		out = append(out, t)
	}
	return out, wrapQuery(rows.Err(), "list topics")
}

// Send stores one message. Locks are always taken in the same order, so
// concurrent sends cannot deadlock: first the sender's row, then the mailboxes
// of the recipients sorted by id.
func (r *AgentMessageRepo) Send(ctx context.Context, p appagentmsg.SendParams) (*dmsg.Receipt, error) {
	var receipt *dmsg.Receipt
	err := r.store.InTx(ctx, func(ctx context.Context) error {
		if err := r.takeToken(ctx, p); err != nil {
			return err
		}
		earlier, err := r.earlierSend(ctx, p)
		if err != nil || earlier != nil {
			receipt = earlier
			return err
		}
		recipients, err := r.recipients(ctx, p)
		if err != nil {
			return err
		}
		accepted, err := r.lockMailboxes(ctx, p, recipients)
		if err != nil {
			return err
		}
		if p.Topic == "" && len(accepted) == 0 {
			return apperrors.RateLimited("the recipient's mailbox is full").WithDetail("limit", "mailbox")
		}
		receipt, err = r.insertMessage(ctx, p, accepted, len(recipients)-len(accepted))
		return err
	})
	if err != nil {
		return nil, err
	}
	return receipt, nil
}

// takeToken takes one token from the sender's bucket and keeps the row locked.
func (r *AgentMessageRepo) takeToken(ctx context.Context, p appagentmsg.SendParams) error {
	perSecond := float64(p.Limits.RatePerMinute) / 60
	tag, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO agent_message_senders AS s (tenant_id, identity_id, tokens, refilled_at)
		VALUES ($1, $2, $3::float8 - 1, clock_timestamp())
		ON CONFLICT (tenant_id, identity_id) DO UPDATE
		SET tokens = LEAST($3::float8, s.tokens + $4::float8 * GREATEST(0, EXTRACT(EPOCH FROM clock_timestamp() - s.refilled_at))) - 1,
		    refilled_at = clock_timestamp()
		WHERE LEAST($3::float8, s.tokens + $4::float8 * GREATEST(0, EXTRACT(EPOCH FROM clock_timestamp() - s.refilled_at))) >= 1`,
		p.TenantID, p.SenderID, float64(p.Limits.Burst), perSecond)
	if err != nil {
		return wrapQuery(err, "message rate")
	}
	if tag.RowsAffected() == 0 {
		return apperrors.RateLimited("too many messages: at most %d per minute", p.Limits.RatePerMinute).
			WithDetail("limit", "sender_rate").WithDetail("retry_after_ms", int(1000/perSecond)+1)
	}
	return nil
}

// earlierSend returns the receipt of the message already sent under the same
// idempotency key, or nil.
func (r *AgentMessageRepo) earlierSend(ctx context.Context, p appagentmsg.SendParams) (*dmsg.Receipt, error) {
	if p.IdempotencyKey == "" {
		return nil, nil
	}
	earlier := &dmsg.Receipt{Duplicate: true}
	var hash string
	err := r.store.db(ctx).QueryRow(ctx, `
		SELECT id, created_at, expires_at, recipients, skipped, request_hash
		FROM agent_messages WHERE tenant_id=$1 AND sender_id=$2 AND idempotency_key=$3`,
		p.TenantID, p.SenderID, p.IdempotencyKey).
		Scan(&earlier.ID, &earlier.CreatedAt, &earlier.ExpiresAt, &earlier.Recipients, &earlier.Skipped, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapQuery(err, "idempotency key")
	}
	if hash != p.RequestHash {
		return nil, apperrors.Conflict("the idempotency key was already used for a different message")
	}
	return earlier, nil
}

// recipients resolves the target to active identities of the tenant. A topic
// message is not returned to its own sender.
func (r *AgentMessageRepo) recipients(ctx context.Context, p appagentmsg.SendParams) ([]string, error) {
	db := r.store.db(ctx)
	switch {
	case p.IdentityID != "":
		party, err := r.ActiveParty(ctx, p.TenantID, p.IdentityID)
		if err != nil {
			return nil, err
		}
		return []string{party.IdentityID}, nil
	case p.EndpointID != "":
		endpoint, err := r.GetLiveEndpoint(ctx, p.TenantID, p.EndpointID)
		if err != nil {
			return nil, err
		}
		return []string{endpoint.IdentityID}, nil
	}
	rows, err := db.Query(ctx, `
		SELECT t.identity_id::text FROM agent_topic_subscriptions t
		JOIN identities i ON i.id = t.identity_id AND i.status = 'active'
		WHERE t.tenant_id=$1 AND t.topic=$2 AND t.identity_id <> $3`, p.TenantID, p.Topic, p.SenderID)
	if err != nil {
		return nil, wrapQuery(err, "topic subscribers")
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, wrapQuery(err, "topic subscribers")
	}
	slices.Sort(ids)
	return ids, nil
}

// lockMailboxes locks the mailboxes in the given order and returns the
// recipients whose mailbox still has room.
func (r *AgentMessageRepo) lockMailboxes(ctx context.Context, p appagentmsg.SendParams, recipients []string) ([]string, error) {
	db := r.store.db(ctx)
	for _, recipient := range recipients {
		if _, err := db.Exec(ctx, `
			INSERT INTO agent_mailboxes AS m (tenant_id, identity_id) VALUES ($1,$2)
			ON CONFLICT (tenant_id, identity_id) DO UPDATE SET last_seq = m.last_seq`, p.TenantID, recipient); err != nil {
			return nil, wrapQuery(err, "lock mailbox")
		}
	}
	// A new statement, so it sees everything committed before the locks.
	rows, err := db.Query(ctx, `
		SELECT recipient_id::text FROM agent_message_deliveries
		WHERE tenant_id=$1 AND recipient_id = ANY($2::text[]::uuid[]) AND acked_at IS NULL AND expires_at > clock_timestamp()
		GROUP BY recipient_id HAVING count(*) >= $3`, p.TenantID, recipients, p.Limits.Mailbox)
	if err != nil {
		return nil, wrapQuery(err, "mailbox size")
	}
	full, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, wrapQuery(err, "mailbox size")
	}
	accepted := []string{}
	for _, recipient := range recipients {
		if !slices.Contains(full, recipient) {
			accepted = append(accepted, recipient)
		}
	}
	return accepted, nil
}

func (r *AgentMessageRepo) insertMessage(ctx context.Context, p appagentmsg.SendParams, accepted []string, skipped int) (*dmsg.Receipt, error) {
	db := r.store.db(ctx)
	receipt := &dmsg.Receipt{ID: p.ID, Recipients: len(accepted), Skipped: skipped}
	if err := db.QueryRow(ctx, `
		INSERT INTO agent_messages (id, tenant_id, sender_id, kind, endpoint_id, topic, reply_to, correlation_id, task_id,
		                            body, idempotency_key, request_hash, recipients, skipped, created_at, expires_at)
		SELECT $1::uuid, $2::uuid, $3::uuid, $4::text, $5::uuid, $6::text, $7::uuid, $8::text, $9::uuid,
		       $10::json, $11::text, $12::text, $13::int, $14::int, t.now, t.now + make_interval(secs => $15)
		FROM (SELECT clock_timestamp() AS now) t
		RETURNING created_at, expires_at`,
		p.ID, p.TenantID, p.SenderID, string(p.Kind), ptrFromString(p.EndpointID), ptrFromString(p.Topic),
		ptrFromString(p.ReplyTo), p.CorrelationID, ptrFromString(p.TaskID), []byte(p.Body), ptrFromString(p.IdempotencyKey),
		p.RequestHash, receipt.Recipients, skipped, p.TTL.Seconds()).Scan(&receipt.CreatedAt, &receipt.ExpiresAt); err != nil {
		return nil, wrapQuery(err, "store message")
	}
	// The notification is delivered if and only if the message is committed.
	_, err := db.Exec(ctx, `
		WITH next AS (
			UPDATE agent_mailboxes SET last_seq = last_seq + 1
			WHERE tenant_id=$2 AND identity_id = ANY($3::text[]::uuid[])
			RETURNING identity_id, last_seq
		), delivered AS (
			INSERT INTO agent_message_deliveries (message_id, tenant_id, recipient_id, seq, expires_at)
			SELECT $1::uuid, $2::uuid, identity_id, last_seq, $4::timestamptz FROM next
			RETURNING recipient_id
		)
		SELECT pg_notify('`+AgentMessagesChannel+`', recipient_id::text) FROM delivered`,
		p.ID, p.TenantID, accepted, receipt.ExpiresAt)
	if err != nil {
		return nil, wrapQuery(err, "deliver message")
	}
	return receipt, nil
}

func (r *AgentMessageRepo) ListPending(ctx context.Context, tenantID, recipientID, endpointID string, cursor int64, limit int) ([]dmsg.Message, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT m.id, d.seq, m.kind, i.id, i.username, i.display_name, i.type, m.endpoint_id, m.topic, m.reply_to,
		       m.correlation_id, m.task_id, m.idempotency_key, m.body, m.created_at, m.expires_at
		FROM agent_message_deliveries d
		JOIN agent_messages m ON m.id = d.message_id
		JOIN identities i ON i.id = m.sender_id
		WHERE d.tenant_id=$1 AND d.recipient_id=$2 AND d.acked_at IS NULL AND d.expires_at > clock_timestamp()
		  AND d.seq > $3 AND ($4::uuid IS NULL OR m.endpoint_id IS NULL OR m.endpoint_id = $4::uuid)
		ORDER BY d.seq LIMIT $5`, tenantID, recipientID, cursor, ptrFromString(endpointID), limit)
	if err != nil {
		return nil, wrapQuery(err, "read messages")
	}
	defer rows.Close()
	var out []dmsg.Message
	for rows.Next() {
		var m dmsg.Message
		var body []byte
		if err := rows.Scan(&m.ID, &m.Seq, &m.Kind, &m.Sender.IdentityID, &m.Sender.Username, &m.Sender.DisplayName,
			&m.Sender.Type, &m.EndpointID, &m.Topic, &m.ReplyTo, &m.CorrelationID, &m.TaskID, &m.IdempotencyKey, &body,
			&m.CreatedAt, &m.ExpiresAt); err != nil {
			return nil, wrapQuery(err, "message")
		}
		m.Body = body
		out = append(out, m)
	}
	return out, wrapQuery(rows.Err(), "read messages")
}

func (r *AgentMessageRepo) Ack(ctx context.Context, tenantID, recipientID, messageID string) (*dmsg.Ack, error) {
	ack := &dmsg.Ack{MessageID: messageID}
	err := r.store.db(ctx).QueryRow(ctx, `
		UPDATE agent_message_deliveries SET acked_at = COALESCE(acked_at, clock_timestamp())
		WHERE tenant_id=$1 AND recipient_id=$2 AND message_id=$3 RETURNING acked_at`,
		tenantID, recipientID, messageID).Scan(&ack.AckedAt)
	if err != nil {
		return nil, wrapQuery(err, "message")
	}
	return ack, nil
}

func (r *AgentMessageRepo) ActiveParty(ctx context.Context, tenantID, identityID string) (*dmsg.Party, error) {
	var p dmsg.Party
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT id, username, display_name, type FROM identities WHERE tenant_id=$1 AND id=$2 AND status='active'`,
		tenantID, identityID).Scan(&p.IdentityID, &p.Username, &p.DisplayName, &p.Type)
	if err != nil {
		return nil, wrapQuery(err, "identity")
	}
	return &p, nil
}

// PruneAgentMessages deletes up to limit messages older than retain that are
// expired or acknowledged by every recipient, and endpoints whose lease ended
// over an hour ago. It returns the number of messages deleted. The retention
// is also how long an idempotency key is remembered.
func (r *AgentMessageRepo) PruneAgentMessages(ctx context.Context, retain time.Duration, limit int) (int64, error) {
	db := r.store.db(ctx)
	if _, err := db.Exec(ctx, `DELETE FROM agent_endpoints WHERE expires_at < now() - interval '1 hour'`); err != nil {
		return 0, wrapQuery(err, "prune endpoints")
	}
	tag, err := db.Exec(ctx, `
		DELETE FROM agent_messages WHERE id IN (
			SELECT m.id FROM agent_messages m
			WHERE m.created_at < now() - make_interval(secs => $1)
			  AND (m.expires_at < now() OR NOT EXISTS (
			        SELECT 1 FROM agent_message_deliveries d WHERE d.message_id = m.id AND d.acked_at IS NULL))
			LIMIT $2 FOR UPDATE OF m SKIP LOCKED)`, retain.Seconds(), limit)
	if err != nil {
		return 0, wrapQuery(err, "prune messages")
	}
	return tag.RowsAffected(), nil
}

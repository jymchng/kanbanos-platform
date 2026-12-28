package mcp

import (
	"context"
	"encoding/json"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// collabTools expose the collaboration APIs (inbox, reviews, handoffs,
// presence, agent event subscriptions and card filing) as MCP tools. They are
// thin adapters: argument decoding only, then one application service call,
// exactly like the REST handlers for the same endpoints.
func collabTools(d ToolDeps) []Tool {
	return []Tool{
		// Inbox (KOS-IMP-03): identity-scoped, never accepts a recipient id.
		{
			Name:        "list_inbox",
			Description: "List the caller's inbox: notifications for mentions, assignments, review requests and other subscribed events, newest first. The recipient is always the authenticated identity. Use filter to narrow to one category and unread to see only unread items.",
			InputSchema: schema(map[string]any{
				"filter": strProp("all|unread|mentioned|assigned|review_requested (empty means all)"),
				"unread": boolProp("only unread notifications"),
				"limit":  numProp("page size, default 50"),
				"offset": numProp("items to skip"),
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Notifications.List(ctx, idn.TenantID, idn.ID, dnotification.InboxFilter{
					Category: argStringOr(a, "filter", ""), UnreadOnly: argBoolOr(a, "unread", false),
				}, pageParams(a))
			},
		},
		{
			Name:        "get_inbox_counts",
			Description: "Return the caller's inbox totals: all, unread, mentioned, assigned and review-requested counts. Use it to decide whether there is anything to read before calling list_inbox.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Notifications.Counts(ctx, idn.TenantID, idn.ID)
			},
		},
		{
			Name:        "mark_inbox_read",
			Description: "Mark one inbox notification read. The notification must belong to the caller's inbox; another identity's notification is not found.",
			InputSchema: schema(map[string]any{
				"notification_id": strProp("notification id from list_inbox"),
			}, "notification_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				notificationID, err := argString(a, "notification_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				if err := d.Notifications.MarkRead(ctx, idn.TenantID, idn.ID, notificationID); err != nil {
					return nil, err
				}
				return map[string]any{"read": true}, nil
			},
		},
		{
			Name:        "mark_all_inbox_read",
			Description: "Mark every unread notification in the caller's inbox read and return how many rows changed.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				marked, err := d.Notifications.MarkAllRead(ctx, idn.TenantID, idn.ID)
				if err != nil {
					return nil, err
				}
				return map[string]any{"marked_read": marked}, nil
			},
		},

		// Review workflow (KOS-IMP-04).
		{
			Name:        "request_review",
			Description: "Ask one or more identities to review a task. Each reviewer gets a review request (re-asking the same reviewer starts a new round) and a review_requested notification. Requires edit on the task.",
			InputSchema: schema(map[string]any{
				"task_id":      strProp("task id"),
				"reviewer_ids": strSliceProp("identity ids to review; at least one"),
				"note":         strProp("optional message to the reviewers"),
			}, "task_id", "reviewer_ids"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.RequestReview(ctx, idn.TenantID, taskID, apptask.RequestReviewInput{
					ReviewerIDs: argStringSlice(a, "reviewer_ids"), Note: argStringOr(a, "note", ""),
				})
			},
		},
		{
			Name:        "record_review_verdict",
			Description: "Record the caller's review verdict on a task: approve, or request_changes with a mandatory summary. Decides the caller's pending review request when one exists; a verdict without a prior request is still recorded. Requires comment on the task.",
			InputSchema: schema(map[string]any{
				"task_id": strProp("task id"),
				"verdict": strProp("approve or request_changes"),
				"summary": strProp("review summary; required when requesting changes, at most 5000 chars"),
			}, "task_id", "verdict"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				verdict, err := argString(a, "verdict")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.RecordReviewVerdict(ctx, idn.TenantID, taskID, apptask.RecordVerdictInput{
					Verdict: dtask.ReviewVerdict(verdict), Summary: argStringOr(a, "summary", ""),
				})
			},
		},
		{
			Name:        "list_reviews",
			Description: "List every review request on a task with its reviewer, status (pending/approved/changes_requested/dismissed), verdict and summary.",
			InputSchema: schema(map[string]any{"task_id": strProp("task id")}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.ListReviews(ctx, idn.TenantID, taskID)
			},
		},
		{
			Name:        "get_review_queue",
			Description: "List the pending review requests addressed to the caller, across all tasks. Use it to find reviews waiting on you, then call record_review_verdict.",
			InputSchema: schema(map[string]any{
				"limit":  numProp("page size, default 50"),
				"offset": numProp("items to skip"),
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.ReviewQueue(ctx, idn.TenantID, idn.ID, pageParams(a))
			},
		},

		// Handoff notes (KOS-IMP-05).
		{
			Name:        "create_handoff",
			Description: "Write a structured handoff note on a task: what was done, decisions, artifact links and open questions, for the next agent or person picking it up. The task's current state is captured on the record. Requires comment on the task.",
			InputSchema: schema(map[string]any{
				"task_id":        strProp("task id"),
				"summary":        strProp("what the next owner needs to know (required, at most 5000 chars)"),
				"to_identity_id": strProp("identity taking over"),
				"to_role":        strProp("role taking over, e.g. reviewer"),
				"from_role":      strProp("role handing off, e.g. implementer"),
				"decisions":      strSliceProp("decisions made"),
				"artifact_links": strSliceProp("links to branches, PRs, docs or output"),
				"open_questions": strSliceProp("questions the next owner must resolve"),
			}, "task_id", "summary"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				summary, err := argString(a, "summary")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.CreateHandoff(ctx, idn.TenantID, taskID, dagent.HandoffInput{
					Summary:       summary,
					ToIdentityID:  argStringOr(a, "to_identity_id", ""),
					ToRole:        argStringOr(a, "to_role", ""),
					FromRole:      argStringOr(a, "from_role", ""),
					Decisions:     argStringSlice(a, "decisions"),
					ArtifactLinks: argStringSlice(a, "artifact_links"),
					OpenQuestions: argStringSlice(a, "open_questions"),
				})
			},
		},
		{
			Name:        "list_handoffs",
			Description: "List the handoff notes recorded on a task, oldest first: summary, roles, decisions, artifacts and open questions.",
			InputSchema: schema(map[string]any{"task_id": strProp("task id")}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				if err := d.Tasks.RequireReadable(ctx, idn.TenantID, taskID); err != nil {
					return nil, err
				}
				return d.Agents.ListHandoffs(ctx, idn.TenantID, taskID)
			},
		},

		// Presence (KOS-IMP-07).
		{
			Name:        "heartbeat_agent_presence",
			Description: "Record that the calling agent is alive and what it is doing: status, active task count and task ids. Upserts the presence row and feeds the board activity feed. Only identities with an agent profile can heartbeat, and only for themselves.",
			InputSchema: schema(map[string]any{
				"status":            strProp("available|busy|disabled|offline; defaults to the profile status"),
				"active_task_count": numProp("tasks currently worked on; must be >= 0"),
				"task_ids":          strSliceProp("tasks currently worked on"),
				"metadata":          map[string]any{"type": "object", "description": "free-form presence metadata"},
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				in := appagent.HeartbeatInput{TaskIDs: argStringSlice(a, "task_ids")}
				if v, ok := a["status"].(string); ok && v != "" {
					st := dagent.Status(v)
					in.Status = &st
				}
				if _, ok := a["active_task_count"].(float64); ok {
					n := argIntOr(a, "active_task_count", 0)
					in.ActiveTaskCount = &n
				}
				if v, ok := a["metadata"].(map[string]any); ok {
					in.Metadata = mustJSONRaw(v)
				}
				return d.Agents.Heartbeat(ctx, idn.TenantID, in)
			},
		},
		{
			Name:        "list_agent_presence",
			Description: "List agents seen recently, most recently seen first, with their status and active tasks. Use active_within_seconds to widen or narrow the window (default 300s) and status to filter.",
			InputSchema: schema(map[string]any{
				"active_within_seconds": numProp("only agents seen in the last N seconds, default 300"),
				"status":                strProp("available|busy|disabled|offline"),
				"limit":                 numProp("page size, default 50"),
				"offset":                numProp("items to skip"),
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				activeWithin := time.Duration(argIntOr(a, "active_within_seconds", 300)) * time.Second
				if activeWithin < 0 {
					return nil, apperrors.Validation("active_within_seconds must be a non-negative integer")
				}
				var status *dagent.Status
				if v := argStringOr(a, "status", ""); v != "" {
					st := dagent.Status(v)
					if !st.Valid() {
						return nil, apperrors.Validation("unknown agent status %q", v)
					}
					status = &st
				}
				return d.Agents.ListActivePresence(ctx, idn.TenantID, activeWithin, status, pageParams(a))
			},
		},

		// Agent event subscriptions (KOS-IMP-28).
		{
			Name:        "create_agent_subscription",
			Description: "Subscribe the caller to platform events: all events, only some event_types, and optionally only a board or task. Deliveries start after the current latest event (no historical backfill) and are read with list_agent_events. Optionally push them to your Unix domain socket with delivery.",
			InputSchema: schema(map[string]any{
				"name":        strProp("label for the subscription"),
				"event_types": strSliceProp("event types to receive, e.g. task.updated; empty means all"),
				"board_id":    strProp("only events on this board"),
				"task_id":     strProp("only events on this task"),
				"status":      strProp("active or paused; default active"),
				"expires_at":  strProp("RFC3339 expiry; default 7 days, at most 30"),
				"delivery": map[string]any{
					"type": "object", "description": "optional push target {type: uds, path: /absolute/socket.sock}",
					"properties": map[string]any{"type": strProp("uds"), "path": strProp("absolute socket path")},
				},
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				in := appagentevents.CreateInput{
					Name: argStringOr(a, "name", ""), EventTypes: argStringSlice(a, "event_types"),
					BoardID: argStringOr(a, "board_id", ""), TaskID: argStringOr(a, "task_id", ""),
					Status: argStringOr(a, "status", ""),
				}
				if err := appagentevents.ValidateBoardOrTaskID("board_id", in.BoardID); err != nil {
					return nil, err
				}
				if err := appagentevents.ValidateBoardOrTaskID("task_id", in.TaskID); err != nil {
					return nil, err
				}
				if v := argStringOr(a, "expires_at", ""); v != "" {
					t, err := time.Parse(time.RFC3339, v)
					if err != nil {
						return nil, apperrors.Validation("expires_at must be RFC3339")
					}
					in.ExpiresAt = &t
				}
				if m, ok := a["delivery"].(map[string]any); ok {
					in.Delivery = &appagentevents.DeliveryInput{
						Type: argStringOr(m, "type", ""), Path: argStringOr(m, "path", ""),
					}
				}
				return d.AgentEvents.Create(ctx, idn.TenantID, in)
			},
		},
		{
			Name:        "list_agent_subscriptions",
			Description: "List the caller's agent event subscriptions with their filters, status, expiry, pending deliveries and event lag.",
			InputSchema: schema(map[string]any{
				"limit":  numProp("page size, default 50"),
				"offset": numProp("items to skip"),
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.AgentEvents.List(ctx, idn.TenantID, pageParams(a))
			},
		},
		{
			Name:        "get_agent_subscription",
			Description: "Get one of the caller's agent event subscriptions: filters, status, expiry, cursor, delivery target and lag.",
			InputSchema: schema(map[string]any{"subscription_id": strProp("subscription id")}, "subscription_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				subscriptionID, err := argString(a, "subscription_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.AgentEvents.Get(ctx, idn.TenantID, subscriptionID)
			},
		},
		{
			Name:        "update_agent_subscription",
			Description: "Patch one of the caller's agent event subscriptions. Only the fields you pass change; an empty board_id/task_id clears that filter, clear_expires_at removes the expiry, and clear_delivery stops socket push. Setting cursor replays from that event sequence.",
			InputSchema: schema(map[string]any{
				"subscription_id":  strProp("subscription id"),
				"name":             strProp("new label"),
				"event_types":      strSliceProp("replace the event type filter; empty means all"),
				"board_id":         strProp("replace the board filter; empty clears it"),
				"task_id":          strProp("replace the task filter; empty clears it"),
				"status":           strProp("active or paused"),
				"expires_at":       strProp("RFC3339 expiry"),
				"clear_expires_at": boolProp("remove the expiry"),
				"cursor":           numProp("event sequence to resume from"),
				"delivery": map[string]any{
					"type": "object", "description": "replace the push target {type: uds, path: ...}",
					"properties": map[string]any{"type": strProp("uds"), "path": strProp("absolute socket path")},
				},
				"clear_delivery": boolProp("stop pushing to the socket"),
			}, "subscription_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				subscriptionID, err := argString(a, "subscription_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				in := appagentevents.UpdateInput{ClearExpiry: argBoolOr(a, "clear_expires_at", false)}
				if v, ok := a["name"].(string); ok {
					in.Name = &v
				}
				if _, ok := a["event_types"]; ok {
					types := argStringSlice(a, "event_types")
					in.EventTypes = &types
				}
				if v, ok := a["board_id"].(string); ok {
					if err := appagentevents.ValidateBoardOrTaskID("board_id", v); err != nil {
						return nil, err
					}
					in.BoardID = &v
				}
				if v, ok := a["task_id"].(string); ok {
					if err := appagentevents.ValidateBoardOrTaskID("task_id", v); err != nil {
						return nil, err
					}
					in.TaskID = &v
				}
				if v, ok := a["status"].(string); ok {
					in.Status = &v
				}
				if v := argStringOr(a, "expires_at", ""); v != "" {
					t, err := time.Parse(time.RFC3339, v)
					if err != nil {
						return nil, apperrors.Validation("expires_at must be RFC3339")
					}
					in.ExpiresAt = &t
				}
				if _, ok := a["cursor"].(float64); ok {
					cursor := int64(argIntOr(a, "cursor", 0))
					in.Cursor = &cursor
				}
				if argBoolOr(a, "clear_delivery", false) {
					in.Delivery = appagentevents.DeliveryPatch{Set: true}
				} else if m, ok := a["delivery"].(map[string]any); ok {
					in.Delivery = appagentevents.DeliveryPatch{Set: true, Target: &appagentevents.DeliveryInput{
						Type: argStringOr(m, "type", ""), Path: argStringOr(m, "path", ""),
					}}
				}
				return d.AgentEvents.Update(ctx, idn.TenantID, subscriptionID, in)
			},
		},
		{
			Name:        "delete_agent_subscription",
			Description: "Delete one of the caller's agent event subscriptions. Its deliveries are removed too; this cannot be undone.",
			InputSchema: schema(map[string]any{"subscription_id": strProp("subscription id")}, "subscription_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				subscriptionID, err := argString(a, "subscription_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				if err := d.AgentEvents.Delete(ctx, idn.TenantID, subscriptionID); err != nil {
					return nil, err
				}
				return map[string]any{"deleted": true}, nil
			},
		},
		{
			Name:        "list_agent_events",
			Description: "Poll the events delivered to one of the caller's subscriptions, oldest first, with replay. Leave cursor out to continue from the subscription's stored cursor; the page returns next_cursor and has_more. Ack each delivery you have handled with ack_agent_event.",
			InputSchema: schema(map[string]any{
				"subscription_id": strProp("subscription id"),
				"cursor":          numProp("event sequence to read after; omit to use the stored cursor"),
				"limit":           numProp("page size, default 50, max 200"),
			}, "subscription_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				subscriptionID, err := argString(a, "subscription_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				cursor := int64(-1)
				if _, ok := a["cursor"].(float64); ok {
					cursor = int64(argIntOr(a, "cursor", 0))
				}
				return d.AgentEvents.Events(ctx, idn.TenantID, subscriptionID, cursor, argIntOr(a, "limit", 0))
			},
		},
		{
			Name:        "ack_agent_event",
			Description: "Acknowledge an event delivery you have handled so it is not returned again, advancing the subscription cursor. Safe to repeat.",
			InputSchema: schema(map[string]any{"delivery_id": strProp("delivery id from list_agent_events")}, "delivery_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				deliveryID, err := argString(a, "delivery_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.AgentEvents.Ack(ctx, idn.TenantID, deliveryID)
			},
		},

		// Filing cards (KOS-IMP-30).
		{
			Name:        "file_card",
			Description: "File a card for outstanding work you found but cannot finish now: a follow-up, blocker, cleanup or investigation. You become its reporter and creator, and it is linked to its origin task. kind is required. The workspace comes from parent_id or board_id (never from an argument), so pass at least one of them.",
			InputSchema: schema(map[string]any{
				"title":          strProp("card title, 2-300 chars"),
				"type_key":       strProp("task type key (from list_task_types)"),
				"kind":           strProp("follow_up|blocker|cleanup|investigation"),
				"description":    strProp("what needs doing and why"),
				"priority":       strProp("critical|high|medium|low"),
				"board_id":       strProp("board to file on; its workspace is used"),
				"parent_id":      strProp("origin task to link the card to; its workspace is used"),
				"tags":           strSliceProp("tag names"),
				"blocked_reason": strProp("why you could not continue, at most 2000 chars"),
			}, "title", "type_key", "kind"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				title, err := argString(a, "title")
				if err != nil {
					return nil, err
				}
				typeKey, err := argString(a, "type_key")
				if err != nil {
					return nil, err
				}
				kind, err := argString(a, "kind")
				if err != nil {
					return nil, err
				}
				in := appagent.FileTaskInput{
					Title: title, TypeKey: typeKey, Kind: dagent.FiledKind(kind),
					Description:   argStringOr(a, "description", ""),
					Priority:      dtask.Priority(argStringOr(a, "priority", "")),
					Tags:          argStringSlice(a, "tags"),
					BlockedReason: argStringOr(a, "blocked_reason", ""),
				}
				if v, ok := a["board_id"].(string); ok && v != "" {
					in.BoardID = &v
				}
				if v, ok := a["parent_id"].(string); ok && v != "" {
					in.ParentID = &v
				}
				return d.Agents.FileTask(ctx, in)
			},
		},
		{
			Name:        "list_filed_cards",
			Description: "List the cards the caller filed, newest first, with their provenance (kind, blocked reason, origin task) and the created task.",
			InputSchema: schema(map[string]any{
				"limit":  numProp("page size, default 50"),
				"offset": numProp("items to skip"),
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				if _, err := caller(ctx); err != nil {
					return nil, err
				}
				return d.Agents.ListFiled(ctx, pageParams(a))
			},
		},
	}
}

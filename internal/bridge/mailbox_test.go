package bridge

import (
	"testing"

	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
)

func message(id, key string) dmsg.Message {
	m := dmsg.Message{ID: id}
	if key != "" {
		m.IdempotencyKey = &key
	}
	return m
}

func TestMailboxDeduplicates(t *testing.T) {
	m := newMailbox(3)
	if added, _, _ := m.add(message("a", "k"), "direct"); !added {
		t.Fatal("the first message was not added")
	}
	if added, duplicate, _ := m.add(message("b", "k"), "relay"); added || !duplicate {
		t.Fatalf("a message with the same idempotency key: added=%v duplicate=%v", added, duplicate)
	}
	if added, duplicate, _ := m.add(message("a", "other"), "relay"); added || !duplicate {
		t.Fatalf("a message with the same id: added=%v duplicate=%v", added, duplicate)
	}
	if added, _, _ := m.add(message("b", "other"), "relay"); !added {
		t.Fatal("a distinct message was not added")
	}
}

func TestMailboxBoundAndAck(t *testing.T) {
	m := newMailbox(2)
	m.add(message("a", ""), "relay")
	m.add(message("b", ""), "relay")
	if added, duplicate, full := m.add(message("c", ""), "relay"); added || duplicate || !full {
		t.Fatalf("a full mailbox: added=%v duplicate=%v full=%v", added, duplicate, full)
	}
	entry, ok := m.ack("a")
	if !ok || entry.Msg.ID != "a" {
		t.Fatal("the ack did not find the message")
	}
	if added, _, _ := m.add(message("c", ""), "relay"); !added {
		t.Fatal("the mailbox did not make room after an ack")
	}
	if page := m.list(0, 10); len(page) != 2 {
		t.Fatalf("listed %d messages, want 2", len(page))
	}
}

func TestMailboxOrder(t *testing.T) {
	m := newMailbox(10)
	for _, id := range []string{"a", "b", "c"} {
		m.add(message(id, ""), "relay")
	}
	page := m.list(0, 10)
	if len(page) != 3 || page[0].Msg.ID != "a" || page[2].Msg.ID != "c" {
		t.Fatalf("order = %+v", page)
	}
	page = m.list(2, 10)
	if len(page) != 1 || page[0].Msg.ID != "c" {
		t.Fatalf("after cursor 2: %+v", page)
	}
}

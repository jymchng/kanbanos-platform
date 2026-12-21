package task_test

import (
	"fmt"
	"reflect"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func TestParseMentions(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"empty", "", nil},
		{"single", "hey @alice can you look?", []string{"alice"}},
		{"multiple", "@alice and @bob, please review", []string{"alice", "bob"}},
		{"deduplicated", "@alice @alice @ALICE", []string{"alice"}},
		{"lowercased", "@Alice", []string{"alice"}},
		{"email is not a mention", "write to alice@example.com", nil},
		{"fenced code ignored", "```\n@alice\n```\nbut @bob", []string{"bob"}},
		{"inline code ignored", "`@alice` is a literal, @bob is not", []string{"bob"}},
		{"trailing punctuation trimmed", "@alice.", []string{"alice"}},
		{"parens", "ping (@alice)", []string{"alice"}},
		{"username punctuation kept", "@a-b_c", []string{"a-b_c"}},
		{"bare at sign", "@", nil},
		{"dot only", "@.", nil},
		{"newline separated", "@alice\n@bob", []string{"alice", "bob"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := dtask.ParseMentions(tc.body)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseMentions(%q) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}

func TestParseMentionsCapsResults(t *testing.T) {
	body := ""
	for i := 0; i < dtask.MaxMentions+10; i++ {
		body += fmt.Sprintf("@user%d ", i)
	}
	got := dtask.ParseMentions(body)
	if len(got) != dtask.MaxMentions {
		t.Fatalf("got %d mentions, want %d", len(got), dtask.MaxMentions)
	}
	if got[0] != "user0" || got[len(got)-1] != fmt.Sprintf("user%d", dtask.MaxMentions-1) {
		t.Fatalf("unexpected mention order: first=%q last=%q", got[0], got[len(got)-1])
	}
}

func TestMergeMentions(t *testing.T) {
	cases := []struct {
		name     string
		explicit []string
		resolved []string
		self     string
		want     []string
	}{
		{"empty", nil, nil, "me", nil},
		{"explicit then resolved", []string{"u1"}, []string{"u2"}, "me", []string{"u1", "u2"}},
		{"deduplicated", []string{"u1", "u2"}, []string{"u2", "u3"}, "me", []string{"u1", "u2", "u3"}},
		{"self dropped", []string{"me", "u1"}, []string{"me"}, "me", []string{"u1"}},
		{"empty ids dropped", []string{"", "u1"}, []string{""}, "me", []string{"u1"}},
		{"only self", []string{"me"}, nil, "me", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := dtask.MergeMentions(tc.explicit, tc.resolved, tc.self)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("MergeMentions(%v, %v, %q) = %v, want %v", tc.explicit, tc.resolved, tc.self, got, tc.want)
			}
		})
	}
}

package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
)

func newReplyTimeoutTestLoop(t *testing.T) (*AgentLoop, *bus.MessageBus) {
	t.Helper()

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Workspace:         t.TempDir(),
				ModelName:         "test-model",
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
		},
	}
	msgBus := bus.NewMessageBus()
	al := NewAgentLoop(cfg, msgBus, &mockProvider{})
	// Stop any pending timers when the test ends.
	t.Cleanup(al.stopReplyTimeouts)
	return al, msgBus
}

func TestReplyTimeout_FiresFollowUpInbound(t *testing.T) {
	al, msgBus := newReplyTimeoutTestLoop(t)

	al.RegisterReplyTimeout(
		"agent:cron-job1-abc", "telegram", "chat-42",
		50*time.Millisecond, "Закажи роллы на свой вкус",
	)

	select {
	case msg := <-msgBus.InboundChan():
		if msg.SessionKey != "agent:cron-job1-abc" {
			t.Fatalf("SessionKey = %q, want the registered session", msg.SessionKey)
		}
		if msg.Channel != "telegram" || msg.ChatID != "chat-42" {
			t.Fatalf("delivery target = %s:%s, want telegram:chat-42", msg.Channel, msg.ChatID)
		}
		if !strings.Contains(msg.Content, "[Auto-follow-up]") {
			t.Fatalf("content should carry the follow-up marker, got: %q", msg.Content)
		}
		if !strings.Contains(msg.Content, "Закажи роллы на свой вкус") {
			t.Fatalf("content should carry the on_timeout instruction, got: %q", msg.Content)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the reply-timeout follow-up")
	}
}

func TestReplyTimeout_UserReplyCancelsDeadline(t *testing.T) {
	al, msgBus := newReplyTimeoutTestLoop(t)

	al.RegisterReplyTimeout(
		"agent:cron-job1-abc", "telegram", "chat-42",
		100*time.Millisecond, "act",
	)
	al.clearReplyTimeout("agent:cron-job1-abc")

	select {
	case msg := <-msgBus.InboundChan():
		t.Fatalf("expected no follow-up after the user replied, got: %q", msg.Content)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestReplyTimeout_ReRegisterReplacesDeadline(t *testing.T) {
	al, msgBus := newReplyTimeoutTestLoop(t)

	const sessionKey = "sk_v1_deadline-replace"
	al.RegisterReplyTimeout(sessionKey, "telegram", "chat-42", 50*time.Millisecond, "old")
	al.RegisterReplyTimeout(sessionKey, "telegram", "chat-42", 30*time.Second, "new")

	select {
	case msg := <-msgBus.InboundChan():
		t.Fatalf("the replaced deadline should not fire, got: %q", msg.Content)
	case <-time.After(200 * time.Millisecond):
	}

	// The replacement is still pending; clean it up via the test cleanup.
	if _, ok := al.replyTimeouts.Load(sessionKey); !ok {
		t.Fatal("replacement deadline should still be pending")
	}
}

func TestReplyTimeout_IgnoresInvalidRegistrations(t *testing.T) {
	al, msgBus := newReplyTimeoutTestLoop(t)

	al.RegisterReplyTimeout("", "telegram", "chat-42", time.Second, "act")
	al.RegisterReplyTimeout("agent:cron-x", "", "chat-42", time.Second, "act")
	al.RegisterReplyTimeout("agent:cron-x", "telegram", "", time.Second, "act")
	al.RegisterReplyTimeout("agent:cron-x", "telegram", "chat-42", 0, "act")

	select {
	case msg := <-msgBus.InboundChan():
		t.Fatalf("no follow-up expected for invalid registrations, got: %q", msg.Content)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestStopReplyTimeouts_CancelsAllPending(t *testing.T) {
	al, msgBus := newReplyTimeoutTestLoop(t)

	al.RegisterReplyTimeout("agent:cron-a", "telegram", "chat-42", 50*time.Millisecond, "a")
	al.RegisterReplyTimeout("agent:cron-b", "telegram", "chat-43", 50*time.Millisecond, "b")
	al.stopReplyTimeouts()

	select {
	case msg := <-msgBus.InboundChan():
		t.Fatalf("expected no follow-ups after shutdown cleanup, got: %q", msg.Content)
	case <-time.After(200 * time.Millisecond):
	}
}

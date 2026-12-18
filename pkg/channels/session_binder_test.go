package channels

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
)

func TestSessionBinderBindLookup(t *testing.T) {
	b := NewSessionBinder()
	b.Bind("telegram", "12345", "42", "agent:cron-job1-abc")

	if got := b.Lookup("telegram", "12345", "42"); got != "agent:cron-job1-abc" {
		t.Fatalf("Lookup() = %q, want %q", got, "agent:cron-job1-abc")
	}
	if got := b.Lookup("telegram", "12345", "43"); got != "" {
		t.Fatalf("Lookup(unknown message) = %q, want empty", got)
	}
}

func TestSessionBinderIgnoresEmptyInputs(t *testing.T) {
	b := NewSessionBinder()
	b.Bind("", "12345", "42", "agent:x")
	b.Bind("telegram", "", "42", "agent:x")
	b.Bind("telegram", "12345", "", "agent:x")
	b.Bind("telegram", "12345", "42", "")
	if got := b.Lookup("telegram", "12345", "42"); got != "" {
		t.Fatalf("Lookup() = %q, want empty after empty-input binds", got)
	}
}

func TestSessionBinderRebindOverwrites(t *testing.T) {
	b := NewSessionBinder()
	b.Bind("telegram", "12345", "42", "agent:first")
	b.Bind("telegram", "12345", "42", "agent:second")

	if got := b.Lookup("telegram", "12345", "42"); got != "agent:second" {
		t.Fatalf("Lookup() = %q, want %q", got, "agent:second")
	}
}

func TestSessionBinderExpiresAfterTTL(t *testing.T) {
	b := NewSessionBinder()
	base := time.Now()
	b.nowFn = func() time.Time { return base }

	b.Bind("telegram", "12345", "42", "agent:cron-job1-abc")
	if got := b.Lookup("telegram", "12345", "42"); got != "agent:cron-job1-abc" {
		t.Fatalf("Lookup() = %q, want binding within TTL", got)
	}

	b.nowFn = func() time.Time { return base.Add(sessionBindingTTL + time.Minute) }
	if got := b.Lookup("telegram", "12345", "42"); got != "" {
		t.Fatalf("Lookup() = %q, want empty after TTL expiry", got)
	}
}

func TestSessionBinderIsolatesChatsAndChannels(t *testing.T) {
	b := NewSessionBinder()
	b.Bind("telegram", "111", "42", "agent:chat-a")
	b.Bind("telegram", "222", "42", "agent:chat-b")
	b.Bind("discord", "111", "42", "agent:discord-chat")

	tests := []struct {
		channel, chatID, messageID, want string
	}{
		{"telegram", "111", "42", "agent:chat-a"},
		{"telegram", "222", "42", "agent:chat-b"},
		{"discord", "111", "42", "agent:discord-chat"},
		{"telegram", "333", "42", ""},
	}
	for _, tt := range tests {
		if got := b.Lookup(tt.channel, tt.chatID, tt.messageID); got != tt.want {
			t.Fatalf("Lookup(%q, %q, %q) = %q, want %q",
				tt.channel, tt.chatID, tt.messageID, got, tt.want)
		}
	}
}

func TestSessionBinderLabelBindLookup(t *testing.T) {
	b := NewSessionBinder()
	b.BindLabel("agent:cron-job1-abc", "Заказ еды")

	if got := b.Label("agent:cron-job1-abc"); got != "Заказ еды" {
		t.Fatalf("Label() = %q, want %q", got, "Заказ еды")
	}
	if got := b.Label("agent:cron-other"); got != "" {
		t.Fatalf("Label(unknown) = %q, want empty", got)
	}
}

func TestSessionBinderLabelIgnoresEmptyInputs(t *testing.T) {
	b := NewSessionBinder()
	b.BindLabel("", "name")
	b.BindLabel("agent:x", "")
	if got := b.Label("agent:x"); got != "" {
		t.Fatalf("Label() = %q, want empty after empty-input binds", got)
	}
}

func TestSessionBinderLabelRebindOverwrites(t *testing.T) {
	b := NewSessionBinder()
	b.BindLabel("agent:cron-job1-abc", "first")
	b.BindLabel("agent:cron-job1-abc", "second")

	if got := b.Label("agent:cron-job1-abc"); got != "second" {
		t.Fatalf("Label() = %q, want %q", got, "second")
	}
}

func TestSessionBinderLabelExpiresAfterTTL(t *testing.T) {
	b := NewSessionBinder()
	base := time.Now()
	b.nowFn = func() time.Time { return base }

	b.BindLabel("agent:cron-job1-abc", "Заказ еды")
	if got := b.Label("agent:cron-job1-abc"); got != "Заказ еды" {
		t.Fatalf("Label() = %q, want label within TTL", got)
	}

	b.nowFn = func() time.Time { return base.Add(sessionBindingTTL + time.Minute) }
	if got := b.Label("agent:cron-job1-abc"); got != "" {
		t.Fatalf("Label() = %q, want empty after TTL expiry", got)
	}
}

func TestSessionBinderShortIDAssignAndLookup(t *testing.T) {
	b := NewSessionBinder()
	key := "agent:cron-753ddbf314ac4c89-98757eca-4327-4354-bd2e-6c2a0bd46a66"
	b.BindLabel(key, "Заказ еды")

	shortID := b.SessionShortID(key)
	if shortID == "" {
		t.Fatal("SessionShortID() = empty, want a short id")
	}
	if len(shortID) != shortIDHexLen {
		t.Fatalf("SessionShortID() length = %d, want %d (%q)", len(shortID), shortIDHexLen, shortID)
	}
	// Round-trip: the short id resolves back to the full session key.
	if got := b.LookupSessionID(shortID); got != key {
		t.Fatalf("LookupSessionID(%q) = %q, want %q", shortID, got, key)
	}
	if got := b.LookupSessionID("deadbeef"); got != "" {
		t.Fatalf("LookupSessionID(unknown) = %q, want empty", got)
	}
	// Unknown session has no short id.
	if got := b.SessionShortID("agent:cron-unknown"); got != "" {
		t.Fatalf("SessionShortID(unknown) = %q, want empty", got)
	}
}

func TestSessionBinderShortIDStableOnRebind(t *testing.T) {
	b := NewSessionBinder()
	key := "agent:cron-job1-abc"
	b.BindLabel(key, "first")
	first := b.SessionShortID(key)

	b.BindLabel(key, "second")
	second := b.SessionShortID(key)
	if first != second {
		t.Fatalf("short id changed on rebind: %q -> %q", first, second)
	}
	if got := b.Label(key); got != "second" {
		t.Fatalf("Label() = %q, want %q", got, "second")
	}
}

func TestSessionBinderShortIDCollisionExtendsLength(t *testing.T) {
	b := NewSessionBinder()
	base := time.Now()
	b.nowFn = func() time.Time { return base }

	key := "agent:cron-collision-test"
	// Pre-occupy the key's natural 8-hex prefix with a DIFFERENT session to
	// force a collision, then bind the real key and expect a longer id.
	sum := sha256.Sum256([]byte(key))
	natural := hex.EncodeToString(sum[:])[:shortIDHexLen]
	b.idIndex[natural] = sessionIDEntry{sessionKey: "agent:cron-decoy", at: base}

	b.BindLabel(key, "Заказ еды")

	shortID := b.SessionShortID(key)
	if shortID == natural {
		t.Fatalf("short id collided with decoy (%q) instead of extending", shortID)
	}
	if len(shortID) <= shortIDHexLen {
		t.Fatalf("short id length = %d, want > %d (%q)", len(shortID), shortIDHexLen, shortID)
	}
	// The real key resolves to its (extended) id, and the decoy keeps the
	// original 8-char slot.
	if got := b.LookupSessionID(shortID); got != key {
		t.Fatalf("LookupSessionID(%q) = %q, want %q", shortID, got, key)
	}
	if got := b.LookupSessionID(natural); got != "agent:cron-decoy" {
		t.Fatalf("LookupSessionID(%q) = %q, want decoy", natural, got)
	}
}

func TestSessionBinderShortIDExpiresAfterTTL(t *testing.T) {
	b := NewSessionBinder()
	base := time.Now()
	b.nowFn = func() time.Time { return base }

	key := "agent:cron-job1-abc"
	b.BindLabel(key, "Заказ еды")
	shortID := b.SessionShortID(key)

	b.nowFn = func() time.Time { return base.Add(sessionBindingTTL + time.Minute) }
	if got := b.SessionShortID(key); got != "" {
		t.Fatalf("SessionShortID() = %q, want empty after TTL expiry", got)
	}
	if got := b.LookupSessionID(shortID); got != "" {
		t.Fatalf("LookupSessionID() = %q, want empty after TTL expiry", got)
	}
}

func TestManagerRegisterSessionLabel(t *testing.T) {
	m := &Manager{sessionBinder: NewSessionBinder()}
	m.RegisterSessionLabel("agent:cron-job1-abc", "Заказ еды")

	if got := m.sessionBinder.Label("agent:cron-job1-abc"); got != "Заказ еды" {
		t.Fatalf("Label() = %q, want %q", got, "Заказ еды")
	}
}

func TestPublishOutboundSentBindsDeliveredMessages(t *testing.T) {
	m := &Manager{sessionBinder: NewSessionBinder()}
	msg := bus.OutboundMessage{
		Channel:    "telegram",
		ChatID:     "12345",
		Context:    bus.InboundContext{Channel: "telegram", ChatID: "12345"},
		Content:    "Что заказать?",
		SessionKey: "agent:cron-job1-abc",
	}

	m.publishOutboundSent("telegram", msg, []string{"42", "43"})

	for _, id := range []string{"42", "43"} {
		if got := m.sessionBinder.Lookup("telegram", "12345", id); got != "agent:cron-job1-abc" {
			t.Fatalf("Lookup(%q) = %q, want %q", id, got, "agent:cron-job1-abc")
		}
	}
}

func TestPublishOutboundSentSkipsMessagesWithoutSessionKey(t *testing.T) {
	m := &Manager{sessionBinder: NewSessionBinder()}
	msg := bus.OutboundMessage{
		Channel: "telegram",
		ChatID:  "12345",
		Context: bus.InboundContext{Channel: "telegram", ChatID: "12345"},
		Content: "обычное сообщение",
	}

	m.publishOutboundSent("telegram", msg, []string{"42"})

	if got := m.sessionBinder.Lookup("telegram", "12345", "42"); got != "" {
		t.Fatalf("Lookup() = %q, want empty for session-keyless message", got)
	}
}

// sessionResolvingTestChannel mirrors the telegram channel's session
// resolution: a reply to a bound message routes into that message's session.
type sessionResolvingTestChannel struct {
	*BaseChannel
	binder *SessionBinder
}

func (c *sessionResolvingTestChannel) ResolveInboundSession(_ context.Context, inboundCtx bus.InboundContext) string {
	if c.binder == nil || inboundCtx.ReplyToMessageID == "" {
		return ""
	}
	return c.binder.Lookup(c.Name(), inboundCtx.ChatID, inboundCtx.ReplyToMessageID)
}

// Start, Stop and Send are unused by these tests but required to satisfy the
// Channel interface for SetOwner.
func (c *sessionResolvingTestChannel) Start(_ context.Context) error { return nil }
func (c *sessionResolvingTestChannel) Stop(_ context.Context) error  { return nil }
func (c *sessionResolvingTestChannel) Send(_ context.Context, _ bus.OutboundMessage) ([]string, error) {
	return nil, nil
}

func TestHandleMessageWithContextResolverSetsSessionKey(t *testing.T) {
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()

	binder := NewSessionBinder()
	binder.Bind("test", "chat-1", "42", "agent:cron-job1-abc")

	ch := &sessionResolvingTestChannel{
		BaseChannel: NewBaseChannel("test", nil, msgBus, nil),
		binder:      binder,
	}
	ch.SetOwner(ch)

	err := ch.HandleMessageWithContext(context.Background(), "chat-1", "ответ", nil, bus.InboundContext{
		ChatID:          "chat-1",
		ChatType:        "direct",
		SenderID:        "user-1",
		ReplyToMessageID: "42",
	})
	if err != nil {
		t.Fatalf("HandleMessageWithContext() error = %v", err)
	}

	msg := <-msgBus.InboundChan()
	if msg.SessionKey != "agent:cron-job1-abc" {
		t.Fatalf("SessionKey = %q, want %q", msg.SessionKey, "agent:cron-job1-abc")
	}
}

func TestHandleMessageWithContextUnresolvedReplyKeepsNoSessionKey(t *testing.T) {
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()

	ch := &sessionResolvingTestChannel{
		BaseChannel: NewBaseChannel("test", nil, msgBus, nil),
		binder:      NewSessionBinder(),
	}
	ch.SetOwner(ch)

	// Reply to an unbound message: no session key is set, default routing
	// (main dialog) applies.
	err := ch.HandleMessageWithContext(context.Background(), "chat-1", "текст", nil, bus.InboundContext{
		ChatID:          "chat-1",
		ChatType:        "direct",
		SenderID:        "user-1",
		ReplyToMessageID: "999",
	})
	if err != nil {
		t.Fatalf("HandleMessageWithContext() error = %v", err)
	}

	msg := <-msgBus.InboundChan()
	if msg.SessionKey != "" {
		t.Fatalf("SessionKey = %q, want empty for unbound reply", msg.SessionKey)
	}
}

func TestHandleMessageWithContextPrefixBeatsResolver(t *testing.T) {
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()

	binder := NewSessionBinder()
	binder.Bind("test", "chat-1", "42", "agent:reply-session")

	ch := &sessionResolvingTestChannel{
		BaseChannel: NewBaseChannel("test", nil, msgBus, nil),
		binder:      binder,
	}
	ch.SetOwner(ch)

	// Both an explicit prefix session key (in the context) and a reply target
	// bound to a different session: the prefix wins.
	err := ch.HandleMessageWithContext(context.Background(), "chat-1", "текст", nil, bus.InboundContext{
		ChatID:          "chat-1",
		ChatType:        "direct",
		SenderID:        "user-1",
		ReplyToMessageID: "42",
		SessionKey:      "agent:prefix-session",
	})
	if err != nil {
		t.Fatalf("HandleMessageWithContext() error = %v", err)
	}

	msg := <-msgBus.InboundChan()
	if msg.SessionKey != "agent:prefix-session" {
		t.Fatalf("SessionKey = %q, want %q (prefix must beat reply routing)", msg.SessionKey, "agent:prefix-session")
	}
}

func TestHandleMessageWithContextNoResolverKeepsNoSessionKey(t *testing.T) {
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()

	// Owner without SessionResolver: hook never fires, even with a reply.
	ch := NewBaseChannel("test", nil, msgBus, nil)
	err := ch.HandleMessageWithContext(context.Background(), "chat-1", "текст", nil, bus.InboundContext{
		ChatID:          "chat-1",
		ChatType:        "direct",
		SenderID:        "user-1",
		ReplyToMessageID: "42",
	})
	if err != nil {
		t.Fatalf("HandleMessageWithContext() error = %v", err)
	}

	msg := <-msgBus.InboundChan()
	if msg.SessionKey != "" {
		t.Fatalf("SessionKey = %q, want empty without resolver", msg.SessionKey)
	}
}
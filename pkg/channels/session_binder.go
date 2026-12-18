package channels

import (
	"strings"
	"sync"
	"time"
)

// sessionBindingTTL is how long a delivered-message → session binding stays
// valid. It matches the telegram button-press TTL so replies and button
// presses age out together.
const sessionBindingTTL = 24 * time.Hour

// sessionBinding records the session a delivered message belongs to.
type sessionBinding struct {
	sessionKey string
	sentAt     time.Time
}

// SessionBinder maps delivered outbound message IDs to the sessions that
// produced them, so inbound follow-ups (text replies and button presses) can
// route back into the originating session instead of the chat's default one.
// Bindings expire after sessionBindingTTL; lookups of unknown or expired
// messages return "".
//
// The binder is shared between the Manager (which binds on delivery) and
// channels (which resolve inbound follow-ups via SessionResolver). It is
// channel-agnostic: only channels that implement SessionResolver consume it.
type SessionBinder struct {
	mu    sync.Mutex
	bind  map[string]sessionBinding
	nowFn func() time.Time
}

// NewSessionBinder creates an empty binder.
func NewSessionBinder() *SessionBinder {
	return &SessionBinder{
		bind:  make(map[string]sessionBinding),
		nowFn: time.Now,
	}
}

// sessionBindingKey namespaces bindings by channel and chat so message IDs
// from different chats never collide.
func sessionBindingKey(channel, chatID, messageID string) string {
	return channel + "|" + chatID + "|" + messageID
}

// Bind records that messageID delivered in chatID on channel belongs to
// sessionKey. Empty inputs are ignored. Re-binding the same message overwrites
// the previous session (e.g. a turn-log message re-sent with new content).
func (b *SessionBinder) Bind(channel, chatID, messageID, sessionKey string) {
	if b == nil {
		return
	}
	channel = strings.TrimSpace(channel)
	chatID = strings.TrimSpace(chatID)
	messageID = strings.TrimSpace(messageID)
	sessionKey = strings.TrimSpace(sessionKey)
	if channel == "" || chatID == "" || messageID == "" || sessionKey == "" {
		return
	}

	now := b.nowFn()
	key := sessionBindingKey(channel, chatID, messageID)

	b.mu.Lock()
	defer b.mu.Unlock()
	// Opportunistic sweep: expired entries are dropped while the lock is
	// held. The map stays small (one entry per delivered message within the
	// TTL window), so a full scan per bind is cheap.
	for k, v := range b.bind {
		if now.Sub(v.sentAt) > sessionBindingTTL {
			delete(b.bind, k)
		}
	}
	b.bind[key] = sessionBinding{sessionKey: sessionKey, sentAt: now}
}

// Lookup returns the session key bound to the message, or "" when the message
// is unknown or its binding has expired.
func (b *SessionBinder) Lookup(channel, chatID, messageID string) string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	key := sessionBindingKey(
		strings.TrimSpace(channel),
		strings.TrimSpace(chatID),
		strings.TrimSpace(messageID),
	)
	v, ok := b.bind[key]
	if !ok {
		return ""
	}
	if b.nowFn().Sub(v.sentAt) > sessionBindingTTL {
		delete(b.bind, key)
		return ""
	}
	return v.sessionKey
}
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

// sessionLabel records the human-readable label of a session (e.g. a cron job
// name) and when it was registered.
type sessionLabel struct {
	label string
	at    time.Time
}

// SessionBinder holds session metadata used to route and label side-session
// traffic:
//
//   - message bindings: delivered outbound message IDs → session keys, so
//     inbound follow-ups (text replies and button presses) route back into
//     the originating session instead of the chat's default one;
//   - session labels: session keys → human-readable names (cron job names).
//     Labels drive the visible session tag channels render on that session's
//     messages, and double as the existence check for inbound tag prefixes:
//     a message whose first line carries «#<session key>» routes into that
//     session only while the session is still known (label unexpired).
//
// Both expire after sessionBindingTTL; lookups of unknown or expired entries
// return "". The binder is shared between the Manager (which binds on
// delivery and receives labels from the agent) and channels (which resolve
// follow-ups via SessionResolver and render tags). It is channel-agnostic:
// only channels implementing SessionResolver consume the bindings.
type SessionBinder struct {
	mu     sync.Mutex
	bind   map[string]sessionBinding
	labels map[string]sessionLabel
	nowFn  func() time.Time
}

// NewSessionBinder creates an empty binder.
func NewSessionBinder() *SessionBinder {
	return &SessionBinder{
		bind:   make(map[string]sessionBinding),
		labels: make(map[string]sessionLabel),
		nowFn:  time.Now,
	}
}

// sweepLocked drops expired entries from both maps. Callers must hold b.mu.
// The maps stay small (entries only live within the TTL window), so a full
// scan is cheap.
func (b *SessionBinder) sweepLocked(now time.Time) {
	for k, v := range b.bind {
		if now.Sub(v.sentAt) > sessionBindingTTL {
			delete(b.bind, k)
		}
	}
	for k, v := range b.labels {
		if now.Sub(v.at) > sessionBindingTTL {
			delete(b.labels, k)
		}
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
	b.sweepLocked(now)
	b.bind[key] = sessionBinding{sessionKey: sessionKey, sentAt: now}
}

// BindLabel records the human-readable label for a session (e.g. the cron job
// name). Empty inputs are ignored; re-binding overwrites. Labels drive the
// visible session tag channels render on that session's messages.
func (b *SessionBinder) BindLabel(sessionKey, label string) {
	if b == nil {
		return
	}
	sessionKey = strings.TrimSpace(sessionKey)
	label = strings.TrimSpace(label)
	if sessionKey == "" || label == "" {
		return
	}

	now := b.nowFn()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	b.labels[sessionKey] = sessionLabel{label: label, at: now}
}

// Label returns the label registered for the session, or "" when unknown or
// expired.
func (b *SessionBinder) Label(sessionKey string) string {
	if b == nil {
		return ""
	}
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.labels[sessionKey]
	if !ok {
		return ""
	}
	if b.nowFn().Sub(v.at) > sessionBindingTTL {
		delete(b.labels, sessionKey)
		return ""
	}
	return v.label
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
package channels

import (
	"crypto/sha256"
	"encoding/hex"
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
// name), the short tag ID shown on its messages, and when it was registered.
type sessionLabel struct {
	label   string
	shortID string
	at      time.Time
}

// sessionIDEntry records a session addressable by its short tag ID so an
// inbound «#<id>» tag prefix routes back to the full session key.
type sessionIDEntry struct {
	sessionKey string
	at         time.Time
}

// shortIDHexLen is the default length (in hex chars) of a session's short tag
// ID. 8 hex chars give ~4.3 billion slots, so collisions among the handful of
// active sessions are effectively impossible; BindLabel extends the length on
// the rare collision anyway.
const shortIDHexLen = 8

// SessionBinder holds session metadata used to route and label side-session
// traffic:
//
//   - message bindings: delivered outbound message IDs → session keys, so
//     inbound follow-ups (text replies and button presses) route back into
//     the originating session instead of the chat's default one;
//   - session labels: session keys → human-readable names (cron job names)
//     plus a short collision-safe tag ID. Labels drive the visible session tag
//     channels render on that session's messages («• <name> #<id>»); the short
//     ID is the existence check for inbound tag prefixes — a message whose
//     first line carries «#<id>» routes into that session only while the ID is
//     still known (unexpired). Full session keys also resolve verbatim.
//
// Both expire after sessionBindingTTL; lookups of unknown or expired entries
// return "". The binder is shared between the Manager (which binds on
// delivery and receives labels from the agent) and channels (which resolve
// follow-ups via SessionResolver and render tags). It is channel-agnostic:
// only channels implementing SessionResolver consume the bindings.
type SessionBinder struct {
	mu      sync.Mutex
	bind    map[string]sessionBinding
	labels  map[string]sessionLabel
	idIndex map[string]sessionIDEntry
	nowFn   func() time.Time
}

// NewSessionBinder creates an empty binder.
func NewSessionBinder() *SessionBinder {
	return &SessionBinder{
		bind:    make(map[string]sessionBinding),
		labels:  make(map[string]sessionLabel),
		idIndex: make(map[string]sessionIDEntry),
		nowFn:   time.Now,
	}
}

// sweepLocked drops expired entries from all maps. Callers must hold b.mu.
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
	for k, v := range b.idIndex {
		if now.Sub(v.at) > sessionBindingTTL {
			delete(b.idIndex, k)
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
// name) and assigns it a short tag ID. Empty inputs are ignored; re-binding
// overwrites the label but keeps the session's existing short ID stable. Labels
// drive the visible session tag channels render on that session's messages, and
// the short ID is what an inbound «#<id>» tag prefix carries.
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
	shortID := b.assignShortIDLocked(sessionKey)
	b.labels[sessionKey] = sessionLabel{label: label, shortID: shortID, at: now}
	b.idIndex[shortID] = sessionIDEntry{sessionKey: sessionKey, at: now}
}

// assignShortIDLocked derives a collision-safe short tag ID for a session. It
// takes the first shortIDHexLen chars of the session key's SHA-256 hex; if that
// prefix is already taken by a DIFFERENT session it grows by two chars until
// unique. Re-binding the same session returns its existing ID, so a session's
// tag stays stable across label updates. Callers must hold b.mu.
func (b *SessionBinder) assignShortIDLocked(sessionKey string) string {
	sum := sha256.Sum256([]byte(sessionKey))
	h := hex.EncodeToString(sum[:])
	for n := shortIDHexLen; n <= len(h); n += 2 {
		id := h[:n]
		if existing, ok := b.idIndex[id]; !ok || existing.sessionKey == sessionKey {
			return id
		}
	}
	return h
}

// SessionShortID returns the short tag ID shown on the session's messages, or
// "" when the session has no registered label (or it expired).
func (b *SessionBinder) SessionShortID(sessionKey string) string {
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
	return v.shortID
}

// LookupSessionID resolves a short tag ID back to its full session key, or ""
// when the ID is unknown or expired. This is what inbound tag prefixes use to
// route a pasted «#<id>» back into the originating session.
func (b *SessionBinder) LookupSessionID(shortID string) string {
	if b == nil {
		return ""
	}
	shortID = strings.TrimSpace(shortID)
	if shortID == "" {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.idIndex[shortID]
	if !ok {
		return ""
	}
	if b.nowFn().Sub(v.at) > sessionBindingTTL {
		delete(b.idIndex, shortID)
		return ""
	}
	return v.sessionKey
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
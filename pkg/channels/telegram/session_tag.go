package telegram

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/sipeed/picoclaw/pkg/channels"
)

// sessionTagTokenPattern matches the identifier carried after the «#» of a
// session tag. Two forms are accepted:
//
//   - a full session key (sk_v1_<64-hex> or legacy agent:<...>), routed
//     verbatim — kept so tags copied from older messages still resolve;
//   - a short collision-safe tag ID (lowercase hex, ≥8 chars), the form new
//     messages render, resolved back to the full key via the binder.
//
// Full-key alternatives come first so a key is never mistaken for a hex ID.
const sessionTagTokenPattern = `(?:sk_v1_[0-9a-f]{64}|agent:[A-Za-z0-9._-]+|[0-9a-f]{8,})`

// sessionTagPrefixRe matches a pasted session tag at the very start of a
// message: the full tag line («• Заказ еды #<id>») or a bare «#<id>».
// Trailing whitespace/newline after the tag is consumed so the stripped
// content starts at the user's actual text.
var sessionTagPrefixRe = regexp.MustCompile(
	`^\s*(?:•[^\n]*?#(` + sessionTagTokenPattern + `)|#(` + sessionTagTokenPattern + `))\s*`,
)

// parseSessionTagPrefix reports whether content starts with a session tag.
// It returns the full session key the tag routes to ("" when the tag's target
// is no longer known), the content with the tag stripped, and whether a tag was
// present at all. The caller drops the message when a tag is present but its
// target is unknown (expired or never existed).
func (c *TelegramChannel) parseSessionTagPrefix(content string) (sessionKey string, stripped string, matched bool) {
	if c.sessionBinder == nil {
		return "", content, false
	}
	m := sessionTagPrefixRe.FindStringSubmatch(content)
	if m == nil {
		return "", content, false
	}
	token := m[1]
	if token == "" {
		token = m[2]
	}

	// A full session key pasted verbatim routes directly; the label registry
	// is its existence check.
	if isFullSessionKeyToken(token) {
		if c.sessionBinder.Label(token) == "" {
			return "", content, true
		}
		return token, content[len(m[0]):], true
	}

	// A short tag ID resolves back to the full session key via the binder.
	key := c.sessionBinder.LookupSessionID(token)
	if key == "" {
		return "", content, true
	}
	return key, content[len(m[0]):], true
}

// isFullSessionKeyToken reports whether a tag token is a full session key
// (opaque sk_v1_... or legacy agent:...) rather than a short hex tag ID.
func isFullSessionKeyToken(token string) bool {
	t := strings.ToLower(strings.TrimSpace(token))
	return strings.HasPrefix(t, "sk_v1_") || strings.HasPrefix(t, "agent:")
}

// sessionTag renders the visible session tag for a session:
// «• <label> #<short id>», wrapped in inline code so Telegram renders it
// monospace on the rich path. The short ID is copyable (tap the monospace span)
// and pasteable at the start of a message to route that message back into the
// session (see parseSessionTagPrefix). Returns "" when the session has no
// registered label — only labeled sessions (cron runs) carry a tag; main-dialog
// messages stay clean.
func (c *TelegramChannel) sessionTag(sessionKey string) string {
	if c.sessionBinder == nil {
		return ""
	}
	label := c.sessionBinder.Label(sessionKey)
	if strings.TrimSpace(label) == "" {
		return ""
	}
	shortID := c.sessionBinder.SessionShortID(sessionKey)
	if strings.TrimSpace(shortID) == "" {
		return ""
	}
	tag := sessionTagText(label, shortID)
	if c.richEnabled() {
		return "`" + tag + "`"
	}
	return tag
}

// sessionTagForSegments returns the session tag for the first segment that
// carries a session key, or "" when no segment is labeled.
func (c *TelegramChannel) sessionTagForSegments(segments []channels.TurnLogSegment) string {
	for _, seg := range segments {
		if sk := strings.TrimSpace(seg.SessionKey); sk != "" {
			return c.sessionTag(sk)
		}
	}
	return ""
}

// sessionTagText renders "• <label> #<short id>". The short ID is a stable,
// collision-safe derivation of the session key, so the tag stays short while
// still routing unambiguously back to the session.
func sessionTagText(label, shortID string) string {
	return fmt.Sprintf("• %s #%s", strings.TrimSpace(label), strings.TrimSpace(shortID))
}
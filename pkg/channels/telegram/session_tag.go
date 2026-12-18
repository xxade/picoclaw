package telegram

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/sipeed/picoclaw/pkg/channels"
)

// sessionTagKeyPattern matches the session key forms the agent issues: opaque
// sk_v1_<64-hex> keys and legacy agent:<...> keys (cron runs).
const sessionTagKeyPattern = `(?:sk_v1_[0-9a-f]{64}|agent:[A-Za-z0-9._-]+)`

// sessionTagPrefixRe matches a pasted session tag at the very start of a
// message: the full tag line («• Заказ еды #agent:cron-...») or a bare
// «#<session key>». Trailing whitespace/newline after the tag is consumed so
// the stripped content starts at the user's actual text.
var sessionTagPrefixRe = regexp.MustCompile(`^\s*(?:•[^\n]*?#(` + sessionTagKeyPattern + `)|#(` + sessionTagKeyPattern + `))\s*`)

// parseSessionTagPrefix reports whether content starts with a session tag.
// It returns the session key the tag routes to ("" when the session is no
// longer known), the content with the tag stripped, and whether a tag was
// present at all. The caller drops the message when a tag is present but the
// key is unknown (expired or never existed); routing uses the key verbatim —
// explicit session keys are honored by the agent, so no ID registry is needed.
func (c *TelegramChannel) parseSessionTagPrefix(content string) (sessionKey string, stripped string, matched bool) {
	if c.sessionBinder == nil {
		return "", content, false
	}
	m := sessionTagPrefixRe.FindStringSubmatch(content)
	if m == nil {
		return "", content, false
	}
	key := m[1]
	if key == "" {
		key = m[2]
	}
	if c.sessionBinder.Label(key) == "" {
		return "", content, true
	}
	return key, content[len(m[0]):], true
}

// sessionTag renders the visible session tag for a session:
// «• <label> #<session key>», wrapped in inline code so Telegram renders it
// monospace on the rich path. The full session key is shown verbatim — it is
// copyable (tap the monospace span) and pasteable at the start of a message
// to route that message back into the session (see parseSessionTagPrefix).
// Returns "" when the session has no registered label — only labeled sessions
// (cron runs) carry a tag; main-dialog messages stay clean.
func (c *TelegramChannel) sessionTag(sessionKey string) string {
	if c.sessionBinder == nil {
		return ""
	}
	label := c.sessionBinder.Label(sessionKey)
	if strings.TrimSpace(label) == "" {
		return ""
	}
	tag := sessionTagText(label, sessionKey)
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

// sessionTagText renders "• <label> #<session key>". The key is shown in its
// original form (no shortening): exact keys never collide and the agent routes
// explicit keys directly, so no ID registry is needed.
func sessionTagText(label, sessionKey string) string {
	return fmt.Sprintf("• %s #%s", strings.TrimSpace(label), strings.TrimSpace(sessionKey))
}
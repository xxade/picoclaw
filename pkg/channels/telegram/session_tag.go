package telegram

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/channels"
)

// sessionTag renders the visible session tag for a session: «• <label> #<id>»,
// wrapped in inline code so Telegram renders it monospace on the rich path.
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

// sessionTagText renders "• <label> #<id>". The numeric id is a short stable
// hash of the session key, so the same session always shows the same number
// across its messages.
func sessionTagText(label, sessionKey string) string {
	sum := sha256.Sum256([]byte(sessionKey))
	n := binary.BigEndian.Uint32(sum[:4]) % 1000
	return fmt.Sprintf("• %s #%03d", strings.TrimSpace(label), n)
}
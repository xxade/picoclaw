// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// replyTimeoutEntry is a pending "waiting for the user's answer" deadline for
// one session, registered by the agent via the wait_for_reply tool. When the
// timer fires without a user message having landed in the session, the agent
// is re-woken in that session to act on its own.
type replyTimeoutEntry struct {
	timer     *time.Timer
	channel   string
	chatID    string
	onTimeout string
}

// replyTimeoutPublishGrace bounds how long the fire handler waits for the
// inbound bus to accept the follow-up message when its buffer is full.
const replyTimeoutPublishGrace = 30 * time.Second

// RegisterReplyTimeout implements tools.ReplyTimeoutRegistrar: it starts (or
// replaces) the reply deadline for a session. The agent loop owns the timers
// because only it can re-publish an inbound turn into the bus. In-memory only:
// deadlines do not survive a restart.
func (al *AgentLoop) RegisterReplyTimeout(sessionKey, channel, chatID string, timeout time.Duration, onTimeout string) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" || channel == "" || chatID == "" || timeout <= 0 {
		return
	}

	// Re-registration replaces any pending deadline for the session.
	if prev, loaded := al.replyTimeouts.LoadAndDelete(sessionKey); loaded {
		if old, ok := prev.(*replyTimeoutEntry); ok {
			old.timer.Stop()
		}
	}

	entry := &replyTimeoutEntry{
		channel:   channel,
		chatID:    chatID,
		onTimeout: onTimeout,
	}
	entry.timer = time.AfterFunc(timeout, func() {
		al.fireReplyTimeout(sessionKey, entry)
	})
	al.replyTimeouts.Store(sessionKey, entry)

	logger.InfoCF("agent", "Reply timeout registered", map[string]any{
		"session_key": sessionKey,
		"channel":     channel,
		"chat_id":     chatID,
		"timeout":     timeout.String(),
	})
}

// fireReplyTimeout runs when the deadline expires without a user reply. It
// publishes an inbound turn into the session so the agent wakes up with the
// full history and acts on its own per the stored instruction.
func (al *AgentLoop) fireReplyTimeout(sessionKey string, entry *replyTimeoutEntry) {
	// Only fire while this entry is still the registered one: a user reply
	// (clearReplyTimeout) or a re-registration cancels or replaces it.
	if actual, ok := al.replyTimeouts.Load(sessionKey); !ok || actual != entry {
		return
	}
	al.replyTimeouts.Delete(sessionKey)

	content := fmt.Sprintf(
		"[Auto-follow-up] The user did not answer your question within the timeout you set. "+
			"Do not keep waiting — act on your own per this instruction: %s",
		entry.onTimeout,
	)

	ctx, cancel := context.WithTimeout(context.Background(), replyTimeoutPublishGrace)
	defer cancel()

	if err := al.bus.PublishInbound(ctx, bus.InboundMessage{
		Context: bus.InboundContext{
			Channel:    entry.channel,
			ChatID:     entry.chatID,
			ChatType:   "direct",
			SenderID:   "reply-timeout",
			SessionKey: sessionKey,
		},
		Content:    content,
		SessionKey: sessionKey,
	}); err != nil {
		logger.ErrorCF("agent", "Failed to publish reply-timeout follow-up", map[string]any{
			"session_key": sessionKey,
			"error":       err.Error(),
		})
		return
	}

	logger.InfoCF("agent", "Reply timeout fired, agent re-woken in session", map[string]any{
		"session_key": sessionKey,
		"channel":     entry.channel,
		"chat_id":     entry.chatID,
	})
}

// clearReplyTimeout cancels the pending reply deadline for a session. It is
// called for every inbound message that resolves to the session: any message
// landing there counts as the user answering.
func (al *AgentLoop) clearReplyTimeout(sessionKey string) {
	if sessionKey == "" {
		return
	}
	if prev, loaded := al.replyTimeouts.LoadAndDelete(sessionKey); loaded {
		if entry, ok := prev.(*replyTimeoutEntry); ok {
			entry.timer.Stop()
		}
		logger.InfoCF("agent", "Reply timeout cancelled by user reply", map[string]any{
			"session_key": sessionKey,
		})
	}
}

// stopReplyTimeouts cancels all pending reply deadlines (used on shutdown).
func (al *AgentLoop) stopReplyTimeouts() {
	al.replyTimeouts.Range(func(key, value any) bool {
		al.replyTimeouts.Delete(key)
		if entry, ok := value.(*replyTimeoutEntry); ok {
			entry.timer.Stop()
		}
		return true
	})
}

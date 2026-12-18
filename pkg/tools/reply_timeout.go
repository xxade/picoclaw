// PicoClaw - Ultra-lightweight personal AI agent

package tools

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// MaxReplyTimeoutSeconds caps a reply deadline. Session bindings and button
// presses expire after 24h, so a longer wait could never be answered anyway.
const MaxReplyTimeoutSeconds = 24 * 60 * 60

// ReplyTimeoutRegistrar is implemented by the agent loop, which owns the
// timers: only it can re-publish an inbound turn into the bus when a deadline
// expires. The wait tool delegates all timer lifecycle to it.
type ReplyTimeoutRegistrar interface {
	// RegisterReplyTimeout starts (or replaces) the reply deadline for a
	// session. When it fires without a user message having landed in the
	// session, the agent is woken up again in that session with the
	// onTimeout instruction.
	RegisterReplyTimeout(sessionKey, channel, chatID string, timeout time.Duration, onTimeout string)
}

// WaitTool lets the agent register a reply deadline for a question it just
// asked. It never blocks: the tool returns immediately and the turn ends.
// A user reply (text or button) cancels the deadline; expiry re-wakes the
// agent in the same session so it can act on its own.
type WaitTool struct {
	registrar ReplyTimeoutRegistrar
}

// NewWaitTool creates a wait tool backed by the given registrar.
func NewWaitTool(registrar ReplyTimeoutRegistrar) *WaitTool {
	return &WaitTool{registrar: registrar}
}

func (t *WaitTool) Name() string {
	return "wait_for_reply"
}

func (t *WaitTool) Description() string {
	return "Register a reply deadline for a question you just asked the user. " +
		"Non-blocking: the tool returns immediately and your turn ends normally — never wait inside the turn. " +
		"If the user replies or presses a button, the deadline is cancelled automatically. " +
		"If no reply arrives within 'seconds', you are woken up again in the same session with an " +
		"'[Auto-follow-up]' message and must act on your own per 'on_timeout' (pick the best option and do it, " +
		"e.g. place the order, then tell the user what you decided). " +
		"Call it right after sending a question that needs an answer — one call per question."
}

func (t *WaitTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"seconds": map[string]any{
				"type":        "integer",
				"description": fmt.Sprintf("How long to wait for the user's answer, in seconds (1-%d).", MaxReplyTimeoutSeconds),
			},
			"on_timeout": map[string]any{
				"type":        "string",
				"description": "What to do if the user does not reply in time: a short instruction to your future self (e.g. 'Закажи роллы на свой вкус и сообщи пользователю'). REQUIRED.",
			},
		},
		"required": []string{"seconds", "on_timeout"},
	}
}

func (t *WaitTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	sessionKey := ToolSessionKey(ctx)
	channel := ToolChannel(ctx)
	chatID := ToolChatID(ctx)

	if sessionKey == "" || channel == "" || chatID == "" {
		return ErrorResult("no session context (session_key/channel/chat_id not set). Use this tool in an active conversation, right after sending the question.")
	}

	seconds, errResult := positiveSeconds(args, "seconds")
	if errResult != nil {
		return errResult
	}
	if seconds > MaxReplyTimeoutSeconds {
		return ErrorResult(fmt.Sprintf("seconds must be at most %d (24 hours)", MaxReplyTimeoutSeconds))
	}

	onTimeout, ok := args["on_timeout"].(string)
	if !ok || strings.TrimSpace(onTimeout) == "" {
		return ErrorResult("on_timeout is required: a short instruction for yourself on what to do if the user does not reply (e.g. 'Закажи роллы на свой вкус')")
	}
	onTimeout = strings.TrimSpace(onTimeout)

	t.registrar.RegisterReplyTimeout(sessionKey, channel, chatID, time.Duration(seconds)*time.Second, onTimeout)

	return SilentResult(fmt.Sprintf(
		"Reply deadline registered: waiting %s for the user's answer. Your turn ends now — do not block or repeat the question. "+
			"If the user replies (text or button), the wait is cancelled automatically. "+
			"If the deadline passes with no reply, you will be woken up in this session with an [Auto-follow-up] message instructing you to act on your own: %s",
		formatWaitSeconds(seconds), onTimeout))
}

// formatWaitSeconds renders a human-friendly duration for tool results.
func formatWaitSeconds(seconds int64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	default:
		return fmt.Sprintf("%d s", seconds)
	}
}

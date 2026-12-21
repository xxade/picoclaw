// PicoClaw - Ultra-lightweight personal AI agent

package channels

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/utils"
)

// Turn log: a single growing message per chat that accumulates the agent's
// turn — tool-call lines (grouped into collapsible blocks), narration
// paragraphs, and finally the answer. The first flush replaces the
// "Thinking…" placeholder (so it disappears on the first edit); later flushes
// edit the same message with the full buffer. When the rendered content would
// exceed the channel limit, the caller freezes the current message and starts
// a fresh one (the chain continues across messages).

// TurnLogSegmentKind distinguishes how a segment renders.
type TurnLogSegmentKind int

const (
	// TurnLogSegmentText is a plain markdown paragraph (narration or answer).
	TurnLogSegmentText TurnLogSegmentKind = iota
	// TurnLogSegmentTools is a collapsible block of tool-call lines.
	TurnLogSegmentTools
)

// TurnLogTool is a single tool-call line inside a collapsible block. Arguments
// carry the content of the call — the value of its most content-like argument
// (see utils.FormatToolArgsContent); the model's narration never ends up here —
// it renders as its own text segment between tool blocks.
type TurnLogTool struct {
	Name      string
	Arguments string
}

// TurnLogSegment is one appended chunk of the growing log message.
type TurnLogSegment struct {
	Kind  TurnLogSegmentKind
	Text  string        // TurnLogSegmentText: markdown paragraph
	Tools []TurnLogTool // TurnLogSegmentTools: tool lines
	// Final marks the segment that carries the final answer; renderers use it
	// to hide the Working footer (no decorative prefix is added).
	Final bool
	// SessionKey is the session the segment's outbound message belongs to.
	// Renderers use it (with a session label registry) to prepend a visible
	// session tag; empty for unlabeled traffic.
	SessionKey string
}

// TurnLogRenderer renders log segments into channel-native message content.
// Telegram renders <details> blocks + italics + buttons; other channels may
// render plain text.
type TurnLogRenderer interface {
	RenderTurnLog(segments []TurnLogSegment) string
}

const (
	// DefaultTurnLogThrottle is the minimum interval between edits of the same
	// log message (Telegram rate-limits edits to roughly 1/second per chat).
	DefaultTurnLogThrottle = 2 * time.Second
	// DefaultTurnLogLimit is the rendered-rune threshold before splitting into
	// a new message. Channels override with their own MaxMessageLength.
	DefaultTurnLogLimit = 4000
)

type turnLogSendFunc func(ctx context.Context, content string) (string, error)
type turnLogEditFunc func(ctx context.Context, messageID, content string) error

// turnLog is the per-chat growing-message state machine. It is safe for
// concurrent use: the manager serializes appends per chat through the worker
// queue, but the delayed-flush timer touches it from another goroutine.
type turnLog struct {
	channel  string
	chatID   string
	renderer TurnLogRenderer
	limit    int
	throttle time.Duration

	sendFn turnLogSendFunc
	editFn turnLogEditFunc

	mu         sync.Mutex
	messageID  string
	segments   []TurnLogSegment
	finalized  bool
	pending    bool // buffer changed since the last flush attempt
	lastEditAt time.Time
	flushTimer *time.Timer
	// lastFlushed is the content of the most recent successful send/edit; a
	// flush with identical content is skipped (Telegram rejects no-op edits).
	lastFlushed string

	// flushMu serializes flush goroutines (worker appends, delayed timers,
	// finalize) so edits never race and finalize always observes the outcome
	// of its own flush.
	flushMu sync.Mutex
}

func newTurnLog(
	channel, chatID string,
	renderer TurnLogRenderer,
	limit int,
	throttle time.Duration,
	sendFn turnLogSendFunc,
	editFn turnLogEditFunc,
) *turnLog {
	if limit <= 0 {
		limit = DefaultTurnLogLimit
	}
	if throttle <= 0 {
		throttle = DefaultTurnLogThrottle
	}
	return &turnLog{
		channel:  channel,
		chatID:   chatID,
		renderer: renderer,
		limit:    limit,
		throttle: throttle,
		sendFn:   sendFn,
		editFn:   editFn,
	}
}

// adoptMessage makes the log edit an existing message (the "Thinking…"
// placeholder) instead of sending a new one, so the placeholder's content is
// replaced by the first segment. No-op once a message is already set.
func (tl *turnLog) adoptMessage(messageID string) {
	tl.mu.Lock()
	if tl.messageID == "" {
		tl.messageID = strings.TrimSpace(messageID)
	}
	tl.mu.Unlock()
}

// hasContent reports whether the log already owns a message or segments.
func (tl *turnLog) hasContent() bool {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	return tl.messageID != "" || len(tl.segments) > 0
}

// isFinalized reports whether the log has received its final answer and is
// closed for further appends.
func (tl *turnLog) isFinalized() bool {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	return tl.finalized
}

// messageIDRef returns the current message ID (empty before first send).
func (tl *turnLog) messageIDRef() string {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	return tl.messageID
}

// appendSegment appends seg and flushes (immediately or throttled). It
// reports overflow when appending seg would exceed the channel limit — or
// when seg alone exceeds it and no message exists yet — meaning the caller
// must freeze/roll over to a fresh turn log (or fall back to the legacy path).
func (tl *turnLog) appendSegment(
	ctx context.Context,
	seg TurnLogSegment,
) (overflow bool) {
	tl.mu.Lock()
	if tl.finalized {
		tl.mu.Unlock()
		return false
	}
	if tl.renderedLenWithLocked(seg) > tl.limit {
		tl.mu.Unlock()
		return true
	}
	tl.segments = append(tl.segments, seg)
	tl.pending = true
	needImmediate := tl.messageID == "" || time.Since(tl.lastEditAt) >= tl.throttle
	tl.mu.Unlock()

	if needImmediate {
		tl.flush(ctx)
	} else {
		tl.scheduleFlush(ctx)
	}
	return false
}

// scheduleFlush arms a one-shot timer to flush the buffer after the remaining
// throttle window. Only one timer is active at a time; the buffer is the
// source of truth, so a delayed flush always carries the latest content.
func (tl *turnLog) scheduleFlush(ctx context.Context) {
	tl.mu.Lock()
	if tl.finalized || tl.flushTimer != nil {
		tl.mu.Unlock()
		return
	}
	remaining := tl.throttle - time.Since(tl.lastEditAt)
	if remaining < 0 {
		remaining = 0
	}
	tl.flushTimer = time.AfterFunc(remaining, func() {
		tl.flush(ctx)
	})
	tl.mu.Unlock()
}

// flush sends a new message or edits the existing one with the full rendered
// buffer, then re-flushes while the buffer changed mid-flight (so a segment
// appended during a send/edit is never lost). Throttled callers rely on a
// subsequent flush (append or finalize) to carry the latest state. The
// returned error is from the most recent send/edit attempt.
func (tl *turnLog) flush(ctx context.Context) error {
	tl.flushMu.Lock()
	defer tl.flushMu.Unlock()

	var lastErr error
	for {
		tl.mu.Lock()
		if tl.renderer == nil {
			tl.mu.Unlock()
			return nil
		}
		if tl.flushTimer != nil {
			tl.flushTimer.Stop()
			tl.flushTimer = nil
		}
		content := tl.renderLocked()
		messageID := tl.messageID
		unchanged := messageID != "" && content == tl.lastFlushed
		tl.pending = false
		tl.mu.Unlock()

		if content == "" || unchanged {
			return lastErr
		}

		if messageID == "" {
			newID, err := tl.sendFn(ctx, content)
			if err != nil {
				// Keep messageID empty so the next append/finalize retries
				// the send; nothing is lost because the buffer is the source
				// of truth.
				return err
			}
			newID = strings.TrimSpace(newID)
			if newID == "" {
				return nil
			}
			tl.mu.Lock()
			tl.messageID = newID
			tl.lastEditAt = time.Now()
			tl.lastFlushed = content
			tl.mu.Unlock()
		} else {
			if err := tl.editFn(ctx, messageID, content); err != nil {
				if errors.Is(err, ErrSendFailed) {
					// The message is gone (deleted by the user, etc.):
					// forget it so the next flush sends a fresh message
					// carrying the whole buffer instead of retrying a dead
					// edit forever.
					tl.mu.Lock()
					tl.messageID = ""
					tl.lastFlushed = ""
					tl.mu.Unlock()
				}
				// Otherwise keep state so a later flush retries; do not
				// re-arm a timer here — the next append or finalize retries.
				return err
			}
			tl.mu.Lock()
			tl.lastEditAt = time.Now()
			tl.lastFlushed = content
			tl.mu.Unlock()
		}

		tl.mu.Lock()
		again := tl.pending
		tl.mu.Unlock()
		if !again {
			return nil
		}
		// Buffer changed while flushing: loop with the latest content.
	}
}

// finalize forces an immediate flush of the latest content and marks the log
// complete so no further appends or timers touch it. The returned error
// reflects the final delivery attempt (nil when skipped or delivered).
func (tl *turnLog) finalize(ctx context.Context) error {
	tl.mu.Lock()
	if tl.finalized {
		tl.mu.Unlock()
		return nil
	}
	if tl.flushTimer != nil {
		tl.flushTimer.Stop()
		tl.flushTimer = nil
	}
	tl.finalized = true
	tl.pending = true // ensure the final content is delivered even mid-flush
	tl.mu.Unlock()

	return tl.flush(ctx)
}

// stop cancels any pending timer without finalizing content (used when a turn
// log is discarded, e.g. superseded by a new turn's placeholder).
func (tl *turnLog) stop() {
	tl.mu.Lock()
	if tl.flushTimer != nil {
		tl.flushTimer.Stop()
		tl.flushTimer = nil
	}
	tl.mu.Unlock()
}

// interruptedMarker is the text rendered in place of the Working indicator when
// a turn is interrupted by a newer message (steering): the growing message gets
// this as its final paragraph and the stop button / Working footer collapse.
const interruptedMarker = "Interrupted"

// finalizeInterrupted appends an "Interrupted" final segment and finalizes the
// log so its Working footer (and the stop button it carries) collapses. Used
// when a new message's placeholder supersedes a still-running turn: instead of
// freezing the interrupted message with its button, it is closed with the
// "Interrupted" marker in place of the button.
func (tl *turnLog) finalizeInterrupted(ctx context.Context) error {
	tl.appendSegment(ctx, TurnLogSegment{
		Kind:  TurnLogSegmentText,
		Text:  interruptedMarker,
		Final: true,
	})
	return tl.finalize(ctx)
}

// rendered returns the current rendered content.
func (tl *turnLog) rendered() string {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	return tl.renderLocked()
}

func (tl *turnLog) renderLocked() string {
	if tl.renderer == nil {
		return ""
	}
	return tl.renderer.RenderTurnLog(tl.segments)
}

// renderedLenWithLocked returns the rendered rune count if seg were appended
// now. Callers must hold tl.mu.
func (tl *turnLog) renderedLenWithLocked(seg TurnLogSegment) int {
	if tl.renderer == nil {
		return 0
	}
	segments := make([]TurnLogSegment, 0, len(tl.segments)+1)
	segments = append(segments, tl.segments...)
	segments = append(segments, seg)
	return len([]rune(tl.renderer.RenderTurnLog(segments)))
}

// turnLogSegmentForMessage classifies an outbound message into a turn log
// segment. Tool feedback prefers structured metadata (tool_name /
// tool_arguments in Context.Raw) and falls back to parsing the formatted
// feedback content. The model's narration is never part of a tool line: it
// arrives as its own (text) message and renders as a paragraph.
func turnLogSegmentForMessage(msg bus.OutboundMessage) TurnLogSegment {
	if outboundMessageIsToolFeedback(msg) {
		var tool TurnLogTool
		if msg.Context.Raw != nil {
			tool.Name = strings.TrimSpace(msg.Context.Raw[metadataKeyTurnLogToolName])
			tool.Arguments = strings.TrimSpace(msg.Context.Raw[metadataKeyTurnLogToolArguments])
		}
		if tool.Name == "" && tool.Arguments == "" {
			tool = parseToolFeedbackContent(msg.Content)
		}
		if tool.Name == "" && tool.Arguments == "" {
			// Unparseable feedback: keep it as a plain paragraph rather than
			// dropping information.
			return TurnLogSegment{Kind: TurnLogSegmentText, Text: msg.Content, SessionKey: msg.SessionKey}
		}
		return TurnLogSegment{
			Kind:       TurnLogSegmentTools,
			Tools:      []TurnLogTool{tool},
			SessionKey: msg.SessionKey,
		}
	}
	return TurnLogSegment{
		Kind:       TurnLogSegmentText,
		Text:       msg.Content,
		Final:      outboundMessageIsFinal(msg),
		SessionKey: msg.SessionKey,
	}
}

const (
	// Metadata keys the agent attaches to tool feedback messages so channels
	// can render structured tool info without parsing formatted content.
	metadataKeyTurnLogToolName      = "tool_name"
	metadataKeyTurnLogToolArguments = "tool_arguments"
)

// parseToolFeedbackContent extracts the tool name and the content
// rendering from the formatted tool feedback message produced by
// utils.FormatToolFeedbackMessage:
//
//	🔧 `tool_name`
//	description
//	```json
//	{args preview}
//	```
//
// The description body is intentionally ignored: it carries the model's
// narration, which must render as a paragraph, not inside the tool block.
func parseToolFeedbackContent(content string) TurnLogTool {
	lines := strings.Split(content, "\n")
	tool := TurnLogTool{}
	if len(lines) == 0 {
		return tool
	}
	first := strings.TrimSpace(lines[0])
	first = strings.TrimSpace(strings.TrimPrefix(first, "\U0001f527"))
	if len(first) >= 2 && strings.HasPrefix(first, "`") && strings.HasSuffix(first, "`") {
		first = strings.TrimSpace(first[1 : len(first)-1])
	}
	tool.Name = first

	// Arguments live in the fenced json preview block; render the content from
	// the pretty-printed JSON when it parses, otherwise keep the raw preview.
	var argsLines []string
	inBlock := false
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inBlock = !inBlock
			continue
		}
		if inBlock {
			argsLines = append(argsLines, line)
		}
	}
	if raw := strings.TrimSpace(strings.Join(argsLines, "\n")); raw != "" {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err == nil {
			// Content rendering (empty for an empty object).
			tool.Arguments = utils.FormatToolArgsContent(args, maxParsedToolArgsRunes)
		} else {
			tool.Arguments = raw
		}
	}
	return tool
}

// maxParsedToolArgsRunes caps the content rendering recovered from
// the feedback content when structured metadata is unavailable.
const maxParsedToolArgsRunes = 200

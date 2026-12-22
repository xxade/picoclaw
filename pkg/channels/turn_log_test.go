package channels

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
)

// plainTestRenderer renders segments as simple lines (no rich markup).
type plainTestRenderer struct{}

func (plainTestRenderer) RenderTurnLog(segments []TurnLogSegment) string {
	var b strings.Builder
	for _, seg := range segments {
		if seg.Kind == TurnLogSegmentTools {
			for _, t := range seg.Tools {
				b.WriteString("*" + t.Name + "*\n")
			}
			continue
		}
		b.WriteString(seg.Text)
		b.WriteString("\n")
	}
	return b.String()
}

type turnLogCalls struct {
	mu      sync.Mutex
	sends   []string
	edits   []struct{ id, content string }
	sendErr error
	editErr error
}

func (c *turnLogCalls) recordSend(content string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sends = append(c.sends, content)
	return "msg-1"
}

func (c *turnLogCalls) recordEdit(id, content string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.edits = append(c.edits, struct {
		id, content string
	}{id, content})
}

func newTestTurnLog(
	calls *turnLogCalls,
	limit int,
	throttle time.Duration,
) *turnLog {
	return newTurnLog(
		"telegram", "42",
		plainTestRenderer{},
		limit,
		throttle,
		func(ctx context.Context, content string) (string, error) {
			if calls.sendErr != nil {
				return "", calls.sendErr
			}
			return calls.recordSend(content), nil
		},
		func(ctx context.Context, id, content string) error {
			calls.recordEdit(id, content)
			return calls.editErr
		},
	)
}

func TestTurnLogFirstAppendSends(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 0, 0)

	overflow := tl.appendSegment(context.Background(), TurnLogSegment{
		Kind: TurnLogSegmentText, Text: "hello",
	})
	if overflow {
		t.Fatal("unexpected overflow")
	}
	if len(calls.sends) != 1 || calls.sends[0] != "hello\n" {
		t.Fatalf("expected one send of %q, got %v", "hello\n", calls.sends)
	}
	if tl.messageIDRef() != "msg-1" {
		t.Fatalf("messageID = %q, want msg-1", tl.messageIDRef())
	}
}

func TestTurnLogLaterAppendsEdit(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 0, time.Nanosecond) // effectively no throttle

	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "one"})
	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentTools, Tools: []TurnLogTool{{Name: "web_search"}}})

	if len(calls.sends) != 1 {
		t.Fatalf("expected exactly one send, got %d", len(calls.sends))
	}
	if len(calls.edits) != 1 {
		t.Fatalf("expected exactly one edit, got %d", len(calls.edits))
	}
	if calls.edits[0].id != "msg-1" {
		t.Fatalf("edit target = %q, want msg-1", calls.edits[0].id)
	}
	want := "one\n*web_search*\n"
	if calls.edits[0].content != want {
		t.Fatalf("edit content = %q, want %q", calls.edits[0].content, want)
	}
}

func TestTurnLogAdoptedMessageIsReplacedNotAppendedTo(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 0, 0)
	tl.adoptMessage("placeholder-9")

	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "first"})

	if len(calls.sends) != 0 {
		t.Fatalf("adopted log must not send, got sends %v", calls.sends)
	}
	if len(calls.edits) != 1 || calls.edits[0].id != "placeholder-9" {
		t.Fatalf("expected edit of placeholder-9, got %v", calls.edits)
	}
	if calls.edits[0].content != "first\n" {
		t.Fatalf("first edit must replace placeholder content, got %q", calls.edits[0].content)
	}
}

func TestTurnLogOverflowReportsAndDoesNotAppend(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 10, 0) // limit 10 runes

	if tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "short"}) {
		t.Fatal("short first segment must not overflow")
	}
	overflow := tl.appendSegment(context.Background(), TurnLogSegment{
		Kind: TurnLogSegmentText, Text: strings.Repeat("x", 50),
	})
	if !overflow {
		t.Fatal("oversized segment must report overflow")
	}
	// The oversized segment must not be in the buffer.
	if rendered := tl.rendered(); strings.Contains(rendered, "xxxxx") {
		t.Fatal("overflowed segment was appended to the buffer")
	}
}

func TestTurnLogOversizedFirstSegmentOverflowsEmptyLog(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 10, 0)

	if !tl.appendSegment(context.Background(), TurnLogSegment{
		Kind: TurnLogSegmentText, Text: strings.Repeat("x", 50),
	}) {
		t.Fatal("segment larger than the limit must overflow even before any message exists")
	}
	if len(calls.sends) != 0 {
		t.Fatal("oversized first segment must not be sent")
	}
	if tl.hasContent() {
		t.Fatal("empty overflowing log must have no content")
	}
}

func TestTurnLogThrottleCoalescesThenFinalizeFlushes(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 0, 80*time.Millisecond)

	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "one"}) // sends immediately
	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "two"}) // throttled → timer

	// Give the delayed flush a moment; it must carry BOTH segments.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		calls.mu.Lock()
		n := len(calls.edits)
		calls.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	calls.mu.Lock()
	edits := len(calls.edits)
	var last string
	if edits > 0 {
		last = calls.edits[edits-1].content
	}
	calls.mu.Unlock()

	if edits == 0 {
		t.Fatal("throttled append never flushed")
	}
	if !strings.Contains(last, "one") || !strings.Contains(last, "two") {
		t.Fatalf("delayed flush must carry the whole buffer, got %q", last)
	}
}

func TestTurnLogFinalizeFlushesLatestContent(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 0, time.Hour) // effectively no throttled flushes

	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "one"})
	// "two" lands in the buffer but its flush is throttled an hour out.
	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "two"})

	if err := tl.finalize(context.Background()); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	calls.mu.Lock()
	defer calls.mu.Unlock()
	if len(calls.edits) == 0 {
		t.Fatal("finalize must force an edit")
	}
	last := calls.edits[len(calls.edits)-1].content
	if !strings.Contains(last, "one") || !strings.Contains(last, "two") {
		t.Fatalf("finalize must flush the latest buffer, got %q", last)
	}

	// After finalize, appends are ignored.
	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "three"})
	if strings.Contains(calls.edits[len(calls.edits)-1].content, "three") {
		t.Fatal("append after finalize must be ignored")
	}
}

func TestTurnLogEditFailureSurfacesAtFinalize(t *testing.T) {
	calls := &turnLogCalls{editErr: errTest}
	tl := newTestTurnLog(calls, 0, time.Nanosecond)

	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "one"})
	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "two"})
	err := tl.finalize(context.Background())
	if err == nil {
		t.Fatal("finalize must surface the edit failure")
	}
}

func TestTurnLogSendFailureRetriesOnNextAppend(t *testing.T) {
	calls := &turnLogCalls{sendErr: errTest}
	tl := newTestTurnLog(calls, 0, 0)

	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "one"})
	if tl.messageIDRef() != "" {
		t.Fatal("failed send must not set a message ID")
	}

	calls.sendErr = nil
	tl.appendSegment(context.Background(), TurnLogSegment{Kind: TurnLogSegmentText, Text: "two"})
	if len(calls.sends) != 1 {
		t.Fatalf("next append must retry the send, got %d sends", len(calls.sends))
	}
	if !strings.Contains(calls.sends[0], "two") {
		t.Fatalf("retried send must carry the latest buffer, got %q", calls.sends[0])
	}
}

func TestTurnLogConcurrentAppendsKeepAllSegments(t *testing.T) {
	calls := &turnLogCalls{}
	tl := newTestTurnLog(calls, 0, 0)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tl.appendSegment(context.Background(), TurnLogSegment{
				Kind: TurnLogSegmentText,
				Text: string(rune('a' + i)),
			})
		}(i)
	}
	wg.Wait()
	if err := tl.finalize(context.Background()); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	tl.mu.Lock()
	n := len(tl.segments)
	tl.mu.Unlock()
	if n != 20 {
		t.Fatalf("all 20 segments must be buffered, got %d", n)
	}
}

func TestParseToolFeedbackContent(t *testing.T) {
	content := "🔧 `rostics_api`\nСмотрю комбо в Ростике\n```json\n{\n  \"combo\": \"double\"\n}\n```"
	tool := parseToolFeedbackContent(content)
	if tool.Name != "rostics_api" {
		t.Fatalf("name = %q, want rostics_api", tool.Name)
	}
	// The explanation body is the model's narration: it must NOT end up on the
	// tool line. The content is recovered from the json preview: the priority
	// key list has no "combo", so the single value wins.
	if tool.Arguments != "double" {
		t.Fatalf("arguments = %q, want content double", tool.Arguments)
	}
}

func TestParseToolFeedbackContentNameOnly(t *testing.T) {
	tool := parseToolFeedbackContent("🔧 `web_search`")
	if tool.Name != "web_search" || tool.Arguments != "" {
		t.Fatalf("got %+v, want name=web_search with empty arguments", tool)
	}
}

func TestParseToolFeedbackContentNoEmoji(t *testing.T) {
	// Structured metadata is preferred, but the parser must also handle
	// feedback without the wrench emoji. Narration-only bodies are ignored.
	tool := parseToolFeedbackContent("`memory`\nзаписываю выбор")
	if tool.Name != "memory" || tool.Arguments != "" {
		t.Fatalf("got %+v", tool)
	}
}

func TestParseToolFeedbackContentBrokenJSON(t *testing.T) {
	// Truncated previews (over the feedback length limit) do not parse: keep
	// the raw block so information is not dropped.
	tool := parseToolFeedbackContent("🔧 `exec`\n```json\n{\"command\": \"un")
	if tool.Name != "exec" {
		t.Fatalf("name = %q", tool.Name)
	}
	if !strings.Contains(tool.Arguments, "command") {
		t.Fatalf("arguments = %q, want raw preview", tool.Arguments)
	}
}

func TestTurnLogSegmentForMessagePrefersStructuredRaw(t *testing.T) {
	msg := bus.OutboundMessage{
		Content: "🔧 `fallback`\nparsed narration",
		Context: bus.InboundContext{
			Raw: map[string]string{
				"message_kind":                  "tool_feedback",
				metadataKeyTurnLogToolName:      "structured_name",
				metadataKeyTurnLogToolArguments: "structured",
			},
		},
	}
	seg := turnLogSegmentForMessage(msg)
	if seg.Kind != TurnLogSegmentTools {
		t.Fatalf("kind = %v, want tools", seg.Kind)
	}
	if len(seg.Tools) != 1 || seg.Tools[0].Name != "structured_name" || seg.Tools[0].Arguments != "structured" {
		t.Fatalf("tools = %+v, want structured name+content", seg.Tools)
	}
}

func TestTurnLogSegmentForMessageParsesWhenRawMissing(t *testing.T) {
	msg := bus.OutboundMessage{
		Content: "🔧 `memory`\nзаписываю выбор\n```json\n{}\n```",
		Context: bus.InboundContext{
			Raw: map[string]string{"message_kind": "tool_feedback"},
		},
	}
	seg := turnLogSegmentForMessage(msg)
	if seg.Kind != TurnLogSegmentTools {
		t.Fatalf("kind = %v, want tools", seg.Kind)
	}
	// The narration body is ignored and an empty json object yields no
	// arguments: the line carries the name only.
	if len(seg.Tools) != 1 || seg.Tools[0].Name != "memory" || seg.Tools[0].Arguments != "" {
		t.Fatalf("tools = %+v", seg.Tools)
	}
}

func TestTurnLogSegmentForFinalMarksFinal(t *testing.T) {
	msg := bus.OutboundMessage{
		Content: "Готово!",
		Context: bus.InboundContext{
			Raw: map[string]string{"outbound_kind": "final"},
		},
	}
	seg := turnLogSegmentForMessage(msg)
	if seg.Kind != TurnLogSegmentText || !seg.Final || seg.Text != "Готово!" {
		t.Fatalf("got %+v", seg)
	}
}

// An empty final is the finalization signal for turns that end without a
// publishable answer (handled tool delivery). It must route to the turn log.
func TestShouldRouteToTurnLogRoutesEmptyFinal(t *testing.T) {
	m := &Manager{}
	msg := bus.OutboundMessage{
		Content: "",
		Context: bus.InboundContext{
			Raw: map[string]string{"outbound_kind": "final"},
		},
	}
	if !m.shouldRouteToTurnLog(msg) {
		t.Fatal("expected empty final to route to the turn log")
	}
	// It must also produce a Final segment so the renderer hides the footer.
	seg := turnLogSegmentForMessage(msg)
	if !seg.Final || seg.Text != "" {
		t.Fatalf("got %+v, want empty final segment", seg)
	}
}

// Empty non-final messages (e.g. media or stray empty sends) must not route
// to the turn log.
func TestShouldRouteToTurnLogSkipsEmptyNonFinal(t *testing.T) {
	m := &Manager{}
	msg := bus.OutboundMessage{Content: ""}
	if m.shouldRouteToTurnLog(msg) {
		t.Fatal("expected empty non-final message not to route to the turn log")
	}
}

var errTest = &testError{}

type testError struct{}

func (e *testError) Error() string { return "test error" }

// turnLogIntegrationChannel is a minimal turn-log-capable channel used to
// exercise the manager's deliverTurnLogMessage path end to end.
type turnLogIntegrationChannel struct {
	mockChannel
	mu        sync.Mutex
	sent      []string
	lastEdit  string
	editCount int
	deleted   []string
}

// RenderTurnLog mirrors the Telegram footer logic: a "Working" footer closes
// the log while no final answer has arrived, and disappears once a (possibly
// empty) final segment is present.
func (c *turnLogIntegrationChannel) RenderTurnLog(segments []TurnLogSegment) string {
	var b strings.Builder
	hasFinal := false
	for _, seg := range segments {
		if seg.Final {
			hasFinal = true
		}
		if seg.Kind == TurnLogSegmentTools {
			for _, t := range seg.Tools {
				b.WriteString("*" + t.Name + "*\n")
			}
			continue
		}
		if text := strings.TrimSpace(seg.Text); text != "" {
			b.WriteString(text)
			b.WriteString("\n\n")
		}
	}
	body := strings.TrimRight(b.String(), "\n")
	if body != "" && !hasFinal {
		body += "\n\nWorking"
	}
	return body
}

func (c *turnLogIntegrationChannel) TurnLogSend(ctx context.Context, chatID, content string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, content)
	return "log-msg-1", nil
}

func (c *turnLogIntegrationChannel) TurnLogEdit(ctx context.Context, chatID, messageID, content string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastEdit = content
	c.editCount++
	return nil
}

func (c *turnLogIntegrationChannel) snapshot() (sent []string, lastEdit string, edits int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.sent...), c.lastEdit, c.editCount
}

// DeleteMessage implements channels.MessageDeleter so the manager can remove
// orphaned placeholders (records the deletion for assertions).
func (c *turnLogIntegrationChannel) DeleteMessage(_ context.Context, _ string, messageID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deleted = append(c.deleted, messageID)
	return nil
}

func (c *turnLogIntegrationChannel) deletedSnapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.deleted...)
}

// TestTurnLogEmptyFinalFinalizesLog drives the manager worker directly: a tool
// feedback message opens the log (Working footer visible), then an empty final
// message finalizes it (footer hidden, tool block retained). This is the
// end-to-end path for turns that end with handled tool delivery (send_file).
func TestTurnLogEmptyFinalFinalizesLog(t *testing.T) {
	m := newTestManager()
	m.config = &config.Config{}
	m.config.Agents.Defaults.TurnLog.Enabled = true

	ch := &turnLogIntegrationChannel{}
	w := &channelWorker{
		ch:      ch,
		queue:   make(chan bus.OutboundMessage, 10),
		done:    make(chan struct{}),
		limiter: rate.NewLimiter(rate.Limit(1000), 100),
	}

	ctx := t.Context()
	go m.runWorker(ctx, "telegram", w)

	// 1. Tool feedback opens the growing log; the Working footer is visible.
	toolMsg := bus.OutboundMessage{
		Channel: "telegram",
		ChatID:  "42",
		Content: "🔧 `exec`\n```json\n{\"command\":\"ls\"}\n```",
		Context: bus.InboundContext{
			Channel: "telegram",
			ChatID:  "42",
			Raw: map[string]string{
				"message_kind":   "tool_feedback",
				"tool_name":      "exec",
				"tool_arguments": "ls",
			},
		},
	}
	w.queue <- bus.NormalizeOutboundMessage(toolMsg)

	var sent []string
	var lastEdit string
	var edits int
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sent, lastEdit, edits = ch.snapshot()
		if len(sent) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(sent) == 0 {
		t.Fatal("expected the turn log to be sent after tool feedback")
	}
	if !strings.Contains(sent[0], "Working") {
		t.Fatalf("expected Working footer before the final answer, got %q", sent[0])
	}

	// 2. An empty final (handled delivery signal) finalizes the log.
	finalMsg := bus.OutboundMessage{
		Channel: "telegram",
		ChatID:  "42",
		Content: "",
		Context: bus.InboundContext{
			Channel: "telegram",
			ChatID:  "42",
			Raw:     map[string]string{"outbound_kind": "final"},
		},
	}
	w.queue <- bus.NormalizeOutboundMessage(finalMsg)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sent, lastEdit, edits = ch.snapshot()
		if edits > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if edits == 0 {
		t.Fatal("expected the turn log to be edited at finalize")
	}
	if strings.Contains(lastEdit, "Working") {
		t.Fatalf("Working footer must hide on empty final, got %q", lastEdit)
	}
	if !strings.Contains(lastEdit, "exec") {
		t.Fatalf("tool block must be retained in the finalized log, got %q", lastEdit)
	}
}

// TestRecordPlaceholder_SilentlyFinalizesInterruptedTurnLog verifies that when
// a new message's placeholder supersedes a still-running turn log (steering),
// the abandoned log is closed silently — the Working footer (and the stop button
// it carries) collapses, no marker text is added, and the existing content is
// retained — instead of being left frozen or labeled.
func TestRecordPlaceholder_SilentlyFinalizesInterruptedTurnLog(t *testing.T) {
	m := newTestManager()
	m.config = &config.Config{}
	m.config.Agents.Defaults.TurnLog.Enabled = true

	ch := &turnLogIntegrationChannel{}
	w := &channelWorker{
		ch:      ch,
		queue:   make(chan bus.OutboundMessage, 10),
		done:    make(chan struct{}),
		limiter: rate.NewLimiter(rate.Limit(1000), 100),
	}

	ctx := t.Context()
	go m.runWorker(ctx, "telegram", w)

	// 1. Tool feedback opens the growing log; the Working footer is visible and
	// the log is not finalized (the turn is still running).
	toolMsg := bus.OutboundMessage{
		Channel: "telegram",
		ChatID:  "42",
		Content: "🔧 `exec`\n```json\n{\"command\":\"ls\"}\n```",
		Context: bus.InboundContext{
			Channel: "telegram",
			ChatID:  "42",
			Raw: map[string]string{
				"message_kind":   "tool_feedback",
				"tool_name":      "exec",
				"tool_arguments": "ls",
			},
		},
	}
	w.queue <- bus.NormalizeOutboundMessage(toolMsg)

	var sent []string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sent, _, _ = ch.snapshot()
		if len(sent) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(sent) == 0 || !strings.Contains(sent[0], "Working") {
		t.Fatalf("expected turn log with Working footer, got %v", sent)
	}

	// 2. A new message arrives: its placeholder supersedes the active turn log.
	m.RecordPlaceholder("telegram", "42", "placeholder-2")

	// 3. The abandoned log must be finalized silently: the Working footer (and
	// the stop button it carries) collapses, no marker text is added, and the
	// existing content is retained.
	var lastEdit string
	var edits int
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, lastEdit, edits = ch.snapshot()
		if edits > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if edits == 0 {
		t.Fatal("expected the interrupted turn log to be edited")
	}
	if strings.Contains(lastEdit, "Working") {
		t.Fatalf("Working footer must collapse on interrupt, got %q", lastEdit)
	}
	if strings.Contains(lastEdit, "Interrupted") {
		t.Fatalf("interrupted log must not carry any marker text, got %q", lastEdit)
	}
	if !strings.Contains(lastEdit, "exec") {
		t.Fatalf("tool block must be retained in the interrupted log, got %q", lastEdit)
	}
}

// TestRecordPlaceholder_DeletesOrphanedPlaceholder verifies that a placeholder
// superseded before the turn adopted it into a turn-log (orphaned — no turn-log
// was ever created for it, so it carries only the Working footer and stop
// button) is deleted instead of lingering with its indicator and button. This
// is the common case when messages arrive faster than the turn's first output.
func TestRecordPlaceholder_DeletesOrphanedPlaceholder(t *testing.T) {
	m := newTestManager()
	m.config = &config.Config{}
	m.config.Agents.Defaults.TurnLog.Enabled = true

	ch := &turnLogIntegrationChannel{}
	m.channels["telegram"] = ch

	// First message's placeholder is recorded but not yet adopted into a turn-log.
	m.RecordPlaceholder("telegram", "42", "msg-1")

	// A second message supersedes it before adoption → msg-1 is orphaned.
	m.RecordPlaceholder("telegram", "42", "msg-2")

	// The orphaned placeholder must be deleted (Working footer + button gone).
	var deleted []string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		deleted = ch.deletedSnapshot()
		if len(deleted) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(deleted) == 0 {
		t.Fatal("expected the orphaned placeholder to be deleted")
	}
	if deleted[0] != "msg-1" {
		t.Fatalf("expected msg-1 to be deleted, got %v", deleted)
	}
}

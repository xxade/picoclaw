package channels

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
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

var errTest = &testError{}

type testError struct{}

func (e *testError) Error() string { return "test error" }

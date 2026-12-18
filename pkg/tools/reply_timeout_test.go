package tools

import (
	"context"
	"strings"
	"testing"
	"time"
)

// recordingReplyRegistrar captures RegisterReplyTimeout calls for assertions.
type recordingReplyRegistrar struct {
	calls []replyTimeoutCallRecord
}

type replyTimeoutCallRecord struct {
	sessionKey string
	channel    string
	chatID     string
	timeout    time.Duration
	onTimeout  string
}

func (r *recordingReplyRegistrar) RegisterReplyTimeout(sessionKey, channel, chatID string, timeout time.Duration, onTimeout string) {
	r.calls = append(r.calls, replyTimeoutCallRecord{
		sessionKey: sessionKey,
		channel:    channel,
		chatID:     chatID,
		timeout:    timeout,
		onTimeout:  onTimeout,
	})
}

func waitToolTestContext() context.Context {
	return WithToolSessionContext(
		WithToolContext(context.Background(), "telegram", "chat-42"),
		"main", "agent:cron-job1-abc", nil,
	)
}

func TestWaitTool_RegistersDeadline(t *testing.T) {
	registrar := &recordingReplyRegistrar{}
	tool := NewWaitTool(registrar)

	result := tool.Execute(waitToolTestContext(), map[string]any{
		"seconds":    float64(3600),
		"on_timeout": "Закажи роллы на свой вкус",
	})

	if result.IsError {
		t.Fatalf("expected success, got: %s", result.ForLLM)
	}
	if len(registrar.calls) != 1 {
		t.Fatalf("expected 1 registration, got %d", len(registrar.calls))
	}
	call := registrar.calls[0]
	if call.sessionKey != "agent:cron-job1-abc" || call.channel != "telegram" || call.chatID != "chat-42" {
		t.Fatalf("unexpected registration target: %+v", call)
	}
	if call.timeout != time.Hour {
		t.Fatalf("timeout = %v, want 1h", call.timeout)
	}
	if call.onTimeout != "Закажи роллы на свой вкус" {
		t.Fatalf("onTimeout = %q", call.onTimeout)
	}
	if !strings.Contains(result.ForLLM, "1 h") {
		t.Fatalf("result should mention the human-friendly wait duration, got: %s", result.ForLLM)
	}
	if !result.Silent {
		t.Fatal("result should be silent: the question was already sent, no extra user message")
	}
}

func TestWaitTool_RequiresOnTimeout(t *testing.T) {
	registrar := &recordingReplyRegistrar{}
	tool := NewWaitTool(registrar)
	ctx := waitToolTestContext()

	missing := tool.Execute(ctx, map[string]any{"seconds": float64(60)})
	if !missing.IsError || !strings.Contains(missing.ForLLM, "on_timeout is required") {
		t.Fatalf("expected on_timeout-required error, got: %+v", missing)
	}

	blank := tool.Execute(ctx, map[string]any{"seconds": float64(60), "on_timeout": "   "})
	if !blank.IsError || !strings.Contains(blank.ForLLM, "on_timeout is required") {
		t.Fatalf("expected on_timeout-required error for blank value, got: %+v", blank)
	}

	if len(registrar.calls) != 0 {
		t.Fatal("no deadline should be registered when on_timeout is invalid")
	}
}

func TestWaitTool_RequiresPositiveSeconds(t *testing.T) {
	registrar := &recordingReplyRegistrar{}
	tool := NewWaitTool(registrar)
	ctx := waitToolTestContext()

	for _, seconds := range []any{nil, float64(0), float64(-5), "60"} {
		result := tool.Execute(ctx, map[string]any{
			"seconds":    seconds,
			"on_timeout": "act",
		})
		if !result.IsError || !strings.Contains(result.ForLLM, "seconds must be a positive integer") {
			t.Fatalf("seconds=%v: expected positive-integer error, got: %+v", seconds, result)
		}
	}

	if len(registrar.calls) != 0 {
		t.Fatal("no deadline should be registered when seconds is invalid")
	}
}

func TestWaitTool_RejectsTooLongWait(t *testing.T) {
	registrar := &recordingReplyRegistrar{}
	tool := NewWaitTool(registrar)

	result := tool.Execute(waitToolTestContext(), map[string]any{
		"seconds":    float64(MaxReplyTimeoutSeconds + 1),
		"on_timeout": "act",
	})
	if !result.IsError || !strings.Contains(result.ForLLM, "24 hours") {
		t.Fatalf("expected max-wait error, got: %+v", result)
	}
	if len(registrar.calls) != 0 {
		t.Fatal("no deadline should be registered when seconds exceeds the cap")
	}
}

func TestWaitTool_RequiresSessionContext(t *testing.T) {
	registrar := &recordingReplyRegistrar{}
	tool := NewWaitTool(registrar)

	// Bare channel/chat context without a session key (e.g. tool called
	// outside an agent turn).
	ctx := WithToolContext(context.Background(), "telegram", "chat-42")
	result := tool.Execute(ctx, map[string]any{
		"seconds":    float64(60),
		"on_timeout": "act",
	})
	if !result.IsError || !strings.Contains(result.ForLLM, "no session context") {
		t.Fatalf("expected no-session-context error, got: %+v", result)
	}
	if len(registrar.calls) != 0 {
		t.Fatal("no deadline should be registered without a session context")
	}
}

func TestWaitTool_NameAndSchema(t *testing.T) {
	tool := NewWaitTool(&recordingReplyRegistrar{})
	if tool.Name() != "wait_for_reply" {
		t.Fatalf("Name = %q", tool.Name())
	}
	schema := tool.Parameters()
	required, ok := schema["required"].([]string)
	if !ok || len(required) != 2 {
		t.Fatalf("expected required [seconds on_timeout], got: %v", schema["required"])
	}
}

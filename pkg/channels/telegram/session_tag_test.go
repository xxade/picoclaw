package telegram

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	ta "github.com/mymmrac/telego/telegoapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
)

func TestSessionTagTextFormat(t *testing.T) {
	tag := sessionTagText("Заказ еды", "agent:cron-job1-abc")
	assert.True(t, strings.HasPrefix(tag, "• Заказ еды #"), "tag format: %q", tag)

	// The numeric id is a stable hash: the same session always shows the
	// same number.
	assert.Equal(t, tag, sessionTagText("Заказ еды", "agent:cron-job1-abc"))

	id := strings.TrimPrefix(tag, "• Заказ еды #")
	_, err := strconv.Atoi(id)
	assert.NoError(t, err, "tag id must be numeric: %q", tag)
}

func TestRenderTurnLogLabeledSessionTagRich(t *testing.T) {
	richOn := true
	_, ch := newCallbackTestChannel(t, permissiveCaller())
	ch.tgCfg.RichFormat = &richOn

	binder := channels.NewSessionBinder()
	binder.BindLabel("agent:cron-job1-abc", "Заказ еды")
	ch.SetSessionBinder(binder)

	segments := []channels.TurnLogSegment{
		{
			Kind:       channels.TurnLogSegmentText,
			Text:       "Что заказать?",
			Final:      true,
			SessionKey: "agent:cron-job1-abc",
		},
	}
	got := ch.RenderTurnLog(segments)

	assert.True(t, strings.HasPrefix(got, "`• Заказ еды #"),
		"rich path must lead the log with a monospace (inline code) tag: %q", got)
	assert.Contains(t, got, "Что заказать?")
}

func TestRenderTurnLogLabeledSessionTagPlain(t *testing.T) {
	_, ch := newCallbackTestChannel(t, permissiveCaller()) // rich disabled

	binder := channels.NewSessionBinder()
	binder.BindLabel("agent:cron-job1-abc", "Заказ еды")
	ch.SetSessionBinder(binder)

	segments := []channels.TurnLogSegment{
		{
			Kind:       channels.TurnLogSegmentText,
			Text:       "Что заказать?",
			Final:      true,
			SessionKey: "agent:cron-job1-abc",
		},
	}
	got := ch.RenderTurnLog(segments)

	assert.True(t, strings.HasPrefix(got, "• Заказ еды #"),
		"plain path leads with the tag without markup: %q", got)
	assert.Contains(t, got, "Что заказать?")
}

func TestRenderTurnLogUnlabeledSessionNoTag(t *testing.T) {
	_, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.BindLabel("agent:cron-other-xyz", "Другая задача")
	ch.SetSessionBinder(binder)

	segments := []channels.TurnLogSegment{
		{
			Kind:       channels.TurnLogSegmentText,
			Text:       "Привет!",
			SessionKey: "sk_v1_main-session",
		},
	}
	got := ch.RenderTurnLog(segments)

	assert.False(t, strings.HasPrefix(got, "• "), "unlabeled session must not get a tag: %q", got)
	assert.False(t, strings.HasPrefix(got, "`"), "unlabeled session must not get a tag: %q", got)
	assert.Contains(t, got, "Привет!")
}

func TestSendPrependsSessionTag(t *testing.T) {
	var sentText string
	caller := &stubCaller{
		callFn: func(ctx context.Context, url string, data *ta.RequestData) (*ta.Response, error) {
			if strings.Contains(url, "sendMessage") {
				var params map[string]any
				require.NoError(t, json.Unmarshal(data.BodyRaw, &params))
				sentText, _ = params["text"].(string)
			}
			return successResponse(t), nil
		},
	}
	ch := newTestChannel(t, caller) // rich disabled → legacy send path

	binder := channels.NewSessionBinder()
	binder.BindLabel("agent:cron-job1-abc", "Заказ еды")
	ch.SetSessionBinder(binder)

	_, err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:     "12345",
		Content:    "Что заказать?",
		SessionKey: "agent:cron-job1-abc",
	})
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(sentText, "• Заказ еды #"),
		"sent text must start with the session tag: %q", sentText)
	assert.Contains(t, sentText, "Что заказать?")
}
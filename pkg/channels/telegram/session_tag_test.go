package telegram

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mymmrac/telego"
	ta "github.com/mymmrac/telego/telegoapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels"
)

func TestSessionTagTextFormat(t *testing.T) {
	// The tag carries a short ID, keeping it compact while still routing back
	// unambiguously to the session.
	tag := sessionTagText("Заказ еды", "a1b2c3d4")
	assert.Equal(t, "• Заказ еды #a1b2c3d4", tag)
}

func TestSessionTagUsesShortID(t *testing.T) {
	key := "agent:cron-753ddbf314ac4c89-98757eca-4327-4354-bd2e-6c2a0bd46a66"
	binder := channels.NewSessionBinder()
	binder.BindLabel(key, "Заказ еды")

	ch := newTestChannel(t, permissiveCaller())
	ch.SetSessionBinder(binder)

	tag := ch.sessionTag(key)
	shortID := binder.SessionShortID(key)
	require.NotEmpty(t, shortID)
	// The tag must show the short ID, not the long full key.
	assert.Equal(t, "• Заказ еды #"+shortID, tag)
	assert.NotContains(t, tag, key, "tag must not embed the full session key")
	// Short ID is lowercase hex of the configured length.
	assert.Regexp(t, `^[0-9a-f]{8,}$`, shortID)
}

func TestParseSessionTagPrefix(t *testing.T) {
	key := "agent:cron-753ddbf314ac4c89-98757eca-4327-4354-bd2e-6c2a0bd46a66"
	binder := channels.NewSessionBinder()
	binder.BindLabel(key, "Заказ еды")
	shortID := binder.SessionShortID(key)
	require.NotEmpty(t, shortID)

	ch := newTestChannel(t, permissiveCaller())
	ch.SetSessionBinder(binder)

	tests := []struct {
		name         string
		content      string
		wantKey      string
		wantStripped string
		wantMatched  bool
	}{
		// Short-ID form (what new messages render).
		{
			name:         "short id tag line plus newline",
			content:      "• Заказ еды #" + shortID + "\nсуши",
			wantKey:      key,
			wantStripped: "суши",
			wantMatched:  true,
		},
		{
			name:         "short id tag line same-line text",
			content:      "• Заказ еды #" + shortID + " суши",
			wantKey:      key,
			wantStripped: "суши",
			wantMatched:  true,
		},
		{
			name:         "bare short id",
			content:      "#" + shortID + " суши",
			wantKey:      key,
			wantStripped: "суши",
			wantMatched:  true,
		},
		{
			name:         "short id tag only",
			content:      "• Заказ еды #" + shortID,
			wantKey:      key,
			wantStripped: "",
			wantMatched:  true,
		},
		// Full-key form (backward compat with older messages).
		{
			name:         "full tag line plus newline",
			content:      "• Заказ еды #" + key + "\nсуши",
			wantKey:      key,
			wantStripped: "суши",
			wantMatched:  true,
		},
		{
			name:         "bare full key",
			content:      "#" + key + " суши",
			wantKey:      key,
			wantStripped: "суши",
			wantMatched:  true,
		},
		// Non-matches.
		{
			name:         "plain text untouched",
			content:      "обычное сообщение",
			wantStripped: "обычное сообщение",
			wantMatched:  false,
		},
		{
			name:         "hashtag that is not a session id",
			content:      "#help",
			wantStripped: "#help",
			wantMatched:  false,
		},
		{
			name:         "short number too short to be an id",
			content:      "• Заказ #363",
			wantStripped: "• Заказ #363",
			wantMatched:  false,
		},
		{
			name:         "id mid-line is not a prefix",
			content:      "текст #" + shortID,
			wantStripped: "текст #" + shortID,
			wantMatched:  false,
		},
		// Matched but unknown → not routable (caller drops).
		{
			name:         "unknown short id matched but not routable",
			content:      "• Другое #deadbeef привет",
			wantStripped: "• Другое #deadbeef привет",
			wantMatched:  true,
		},
		{
			name:         "unknown full key matched but not routable",
			content:      "• Другое #agent:cron-unknown-123 привет",
			wantStripped: "• Другое #agent:cron-unknown-123 привет",
			wantMatched:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotKey, gotStripped, gotMatched := ch.parseSessionTagPrefix(tt.content)
			assert.Equal(t, tt.wantMatched, gotMatched)
			assert.Equal(t, tt.wantKey, gotKey)
			assert.Equal(t, tt.wantStripped, gotStripped)
		})
	}
}

func TestParseSessionTagPrefixNoBinder(t *testing.T) {
	ch := newTestChannel(t, permissiveCaller())
	gotKey, gotStripped, gotMatched := ch.parseSessionTagPrefix("• Заказ #agent:cron-x привет")
	assert.False(t, gotMatched, "no binder means tag handling is disabled")
	assert.Equal(t, "• Заказ #agent:cron-x привет", gotStripped)
	assert.Equal(t, "", gotKey)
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

func TestHandleMessage_SessionTagPrefixRoutesToSession(t *testing.T) {
	key := "agent:cron-job1-abc"
	messageBus, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.BindLabel(key, "Заказ еды")
	ch.SetSessionBinder(binder)
	shortID := binder.SessionShortID(key)

	// Route via the rendered short-ID tag form.
	msg := &telego.Message{
		Text:      "• Заказ еды #" + shortID + "\nсуши",
		MessageID: 10,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
		From:      &telego.User{ID: 789, FirstName: "User"},
	}
	err := ch.handleMessage(context.Background(), msg)
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		assert.Equal(t, key, inbound.SessionKey, "tag prefix must route into the session")
		assert.Equal(t, "суши", inbound.Content, "the tag itself must be stripped from the content")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestHandleMessage_FullKeyTagPrefixStillRoutes(t *testing.T) {
	key := "agent:cron-job1-abc"
	messageBus, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.BindLabel(key, "Заказ еды")
	ch.SetSessionBinder(binder)

	// Backward compat: a pasted full-key tag still routes verbatim.
	msg := &telego.Message{
		Text:      "• Заказ еды #" + key + "\nсуши",
		MessageID: 10,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
		From:      &telego.User{ID: 789, FirstName: "User"},
	}
	err := ch.handleMessage(context.Background(), msg)
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		assert.Equal(t, key, inbound.SessionKey)
		assert.Equal(t, "суши", inbound.Content)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestHandleMessage_UnknownSessionTagIgnored(t *testing.T) {
	messageBus, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.BindLabel("agent:cron-known-abc", "Известная задача")
	ch.SetSessionBinder(binder)

	// Unknown short id → dropped.
	msg := &telego.Message{
		Text:      "• Другое #deadbeef привет",
		MessageID: 11,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
		From:      &telego.User{ID: 789, FirstName: "User"},
	}
	err := ch.handleMessage(context.Background(), msg)
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		t.Fatalf("unknown-tag message must be dropped, got %q", inbound.Content)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestHandleMessage_TagOnlyMessageIgnored(t *testing.T) {
	key := "agent:cron-job1-abc"
	messageBus, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.BindLabel(key, "Заказ еды")
	ch.SetSessionBinder(binder)
	shortID := binder.SessionShortID(key)

	// Known tag but no text and no media: nothing to route.
	msg := &telego.Message{
		Text:      "• Заказ еды #" + shortID,
		MessageID: 12,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
		From:      &telego.User{ID: 789, FirstName: "User"},
	}
	err := ch.handleMessage(context.Background(), msg)
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		t.Fatalf("tag-only message must be dropped, got %q", inbound.Content)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestHandleMessage_SessionTagPrefixBeatsReplyRouting(t *testing.T) {
	prefixKey := "agent:cron-prefix-abc"
	replyKey := "agent:cron-reply-xyz"
	messageBus, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.BindLabel(prefixKey, "Префикс")
	binder.BindLabel(replyKey, "Реплай")
	binder.Bind("telegram", "12345", "99", replyKey)
	ch.SetSessionBinder(binder)
	// Owner enables the reply-based resolver hook (as the manager wiring does).
	ch.SetOwner(ch)
	prefixID := binder.SessionShortID(prefixKey)

	msg := &telego.Message{
		Text:      "#" + prefixID + " привет",
		MessageID: 13,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
		From:      &telego.User{ID: 789, FirstName: "User"},
		ReplyToMessage: &telego.Message{
			MessageID: 99,
			Text:      "старое сообщение",
			From:      &telego.User{ID: 789, FirstName: "User"},
		},
	}
	err := ch.handleMessage(context.Background(), msg)
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		assert.Equal(t, prefixKey, inbound.SessionKey,
			"explicit tag prefix must win over reply-based routing")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}
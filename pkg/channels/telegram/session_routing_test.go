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

func permissiveCaller() *stubCaller {
	return &stubCaller{
		callFn: func(ctx context.Context, url string, data *ta.RequestData) (*ta.Response, error) {
			return &ta.Response{Ok: true}, nil
		},
	}
}

func TestResolveInboundSessionReplyRoutesToBoundSession(t *testing.T) {
	_, ch := newCallbackTestChannel(t, permissiveCaller())

	binder := channels.NewSessionBinder()
	binder.Bind("telegram", "12345", "42", "agent:cron-job1-abc")
	ch.SetSessionBinder(binder)

	got := ch.ResolveInboundSession(context.Background(), bus.InboundContext{
		ChatID:          "12345",
		ReplyToMessageID: "42",
	})
	assert.Equal(t, "agent:cron-job1-abc", got)
}

func TestResolveInboundSessionWithoutReplyOrBinder(t *testing.T) {
	_, ch := newCallbackTestChannel(t, permissiveCaller())

	// No reply target: default routing.
	got := ch.ResolveInboundSession(context.Background(), bus.InboundContext{ChatID: "12345"})
	assert.Equal(t, "", got)

	// Binder present but reply unbound: default routing.
	ch.SetSessionBinder(channels.NewSessionBinder())
	got = ch.ResolveInboundSession(context.Background(), bus.InboundContext{
		ChatID:          "12345",
		ReplyToMessageID: "42",
	})
	assert.Equal(t, "", got)
}

func TestHandleCallbackQueryPressRoutesToBoundSession(t *testing.T) {
	var answeredID string
	caller := &stubCaller{
		callFn: func(ctx context.Context, url string, data *ta.RequestData) (*ta.Response, error) {
			if strings.Contains(url, "answerCallbackQuery") {
				var params map[string]any
				require.NoError(t, json.Unmarshal(data.BodyRaw, &params))
				answeredID, _ = params["callback_query_id"].(string)
			}
			return &ta.Response{Ok: true}, nil
		},
	}
	messageBus, ch := newCallbackTestChannel(t, caller)

	binder := channels.NewSessionBinder()
	binder.Bind("telegram", "12345", "42", "agent:cron-job1-abc")
	ch.SetSessionBinder(binder)
	// Owner enables the SessionResolver hook inside HandleMessageWithContext,
	// exactly as the manager wiring does in production.
	ch.SetOwner(ch)

	ch.recordButtonMessage("12345", 42, `<button data="order:yes">Да</button>`)

	srcMsg := &telego.Message{
		MessageID: 42,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
	}
	query := telego.CallbackQuery{
		ID:      "cb-1",
		From:    telego.User{ID: 789, FirstName: "User", Username: "user"},
		Message: srcMsg,
		Data:    "order:yes",
	}

	err := ch.handleCallbackQuery(context.Background(), query)
	require.NoError(t, err)
	assert.Equal(t, "cb-1", answeredID, "callback query should be answered")

	select {
	case inbound := <-messageBus.InboundChan():
		assert.Equal(t, "[button pressed: order:yes]", inbound.Content)
		assert.Equal(t, "agent:cron-job1-abc", inbound.SessionKey,
			"press should route into the session of the button-bearing message")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound button-press message")
	}
}

func TestHandleCallbackQueryUnboundPressKeepsDefaultRouting(t *testing.T) {
	messageBus, ch := newCallbackTestChannel(t, permissiveCaller())
	ch.SetOwner(ch)

	ch.recordButtonMessage("12345", 42, `<button data="order:yes">Да</button>`)

	srcMsg := &telego.Message{
		MessageID: 42,
		Chat:      telego.Chat{ID: 12345, Type: "private"},
	}
	query := telego.CallbackQuery{
		ID:      "cb-2",
		From:    telego.User{ID: 789, FirstName: "User", Username: "user"},
		Message: srcMsg,
		Data:    "order:yes",
	}

	err := ch.handleCallbackQuery(context.Background(), query)
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		assert.Equal(t, "", inbound.SessionKey,
			"press without a session binding must keep default routing")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound button-press message")
	}
}
package telegram

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ta "github.com/mymmrac/telego/telegoapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sipeed/picoclaw/pkg/bus"
)

func TestConvertButtonMarkup_SingleRow(t *testing.T) {
	in := `Готов заказать? <button data="order_yes" style="success">Да</button> <button data="order_no" style="danger">Нет</button>`
	got := convertButtonMarkupForRich(in)
	assert.True(t, strings.Contains(got, "<tg-button-row>"))
	assert.True(t, strings.Contains(got, `<tg-button type="callback_data" data="order_yes" style="success">Да</tg-button>`))
	assert.True(t, strings.Contains(got, `<tg-button type="callback_data" data="order_no" style="danger">Нет</tg-button>`))
	assert.True(t, strings.HasPrefix(got, "Готов заказать? "))
}

func TestConvertButtonMarkup_RowsPerLine(t *testing.T) {
	in := "<button data=\"a\">A</button>\n<button data=\"b\">B</button> <button data=\"c\">C</button>"
	got := convertButtonMarkupForRich(in)
	assert.Equal(t, 2, strings.Count(got, "<tg-button-row>"))
	// Buttons separated by text do not merge into one row.
	in2 := "<button data=\"a\">A</button> text <button data=\"b\">B</button>"
	got2 := convertButtonMarkupForRich(in2)
	assert.Equal(t, 2, strings.Count(got2, "<tg-button-row>"))
	assert.True(t, strings.Contains(got2, " text "))
}

func TestConvertButtonMarkup_URLButton(t *testing.T) {
	got := convertButtonMarkupForRich(`<button url="https://example.com" style="link">Сайт</button>`)
	assert.True(t, strings.Contains(got, `<tg-button type="url" url="https://example.com" style="link">Сайт</tg-button>`))
}

func TestConvertButtonMarkup_InvalidURLDegradesToLabel(t *testing.T) {
	// Telegram rejects the whole message with BUTTON_URL_INVALID for URLs with
	// apostrophes/quotes/whitespace or without http(s) scheme — those buttons
	// must degrade to plain labels instead.
	got := convertButtonMarkupForRich(`<button url="https://rostic's.ru" style="link">Ссылка 🔗</button>`)
	assert.NotContains(t, got, "<tg-button")
	assert.True(t, strings.Contains(got, "Ссылка 🔗"))

	got = convertButtonMarkupForRich(`<button url="ftp://example.com">FTP</button> <button url="https://">nohost</button> <button url="https://exa mple.com">space</button>`)
	assert.NotContains(t, got, "<tg-button")
	assert.True(t, strings.Contains(got, "FTP"))
	assert.True(t, strings.Contains(got, "nohost"))
	assert.True(t, strings.Contains(got, "space"))

	// Valid URLs on the same line survive while invalid ones degrade.
	got = convertButtonMarkupForRich(`<button url="https://example.com/a?b=1&c=2">OK</button> <button url="https://ex'ample.com">BAD</button>`)
	assert.True(t, strings.Contains(got, `<tg-button type="url" url="https://example.com/a?b=1&amp;c=2">OK</tg-button>`))
	assert.NotContains(t, got, "ex&#39;ample")
	assert.True(t, strings.Contains(got, "BAD"))
}

func TestConvertButtonMarkup_Align(t *testing.T) {
	got := convertButtonMarkupForRich(`<button data="a" align="center">A</button> <button data="b">B</button>`)
	assert.True(t, strings.Contains(got, `<tg-button-row align="center">`))
}

func TestConvertButtonMarkup_InvalidDegradesToLabel(t *testing.T) {
	// No action, both actions, oversized data, empty label.
	in := `<button>пусто</button> <button data="x" url="https://e.com">amb</button> <button data="` +
		strings.Repeat("a", 65) + `">long</button> <button data="ok"> </button>`
	got := convertButtonMarkupForRich(in)
	assert.NotContains(t, got, "<tg-button-row>")
	assert.True(t, strings.Contains(got, "пусто"))
	assert.True(t, strings.Contains(got, "amb"))
	assert.True(t, strings.Contains(got, "long"))
}

func TestConvertButtonMarkup_UnknownStyleIgnored(t *testing.T) {
	got := convertButtonMarkupForRich(`<button data="a" style="rainbow">A</button>`)
	assert.True(t, strings.Contains(got, `data="a"`))
	assert.NotContains(t, got, "rainbow")
}

func TestConvertButtonMarkup_EscapesHTML(t *testing.T) {
	// html.EscapeString escapes every &, so entities in the input are
	// double-escaped and Telegram decodes them back to the literal input.
	got := convertButtonMarkupForRich(`<button data="a&b&quot;c">A &lt; B</button>`)
	assert.True(t, strings.Contains(got, `data="a&amp;b&amp;quot;c"`))
	assert.True(t, strings.Contains(got, `A &amp;lt; B</tg-button>`))
}

func TestConvertButtonMarkup_NoTagsUnchanged(t *testing.T) {
	in := "обычный текст **bold** `code`"
	assert.Equal(t, in, convertButtonMarkupForRich(in))
}

func TestConvertButtonMarkup_RowLimit(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 12; i++ {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(`<button data="b` + itoaTest(i) + `">` + itoaTest(i) + `</button>`)
	}
	got := convertButtonMarkupForRich(sb.String())
	assert.Equal(t, markupMaxRows, strings.Count(got, "<tg-button-row>"))
	// Overflow rows degrade to plain labels (one per source line).
	assert.True(t, strings.Contains(got, "10"))
	assert.True(t, strings.Contains(got, "11"))
	assert.True(t, strings.HasSuffix(got, "11 "))
}

func TestStripButtonMarkup(t *testing.T) {
	in := `Вопрос <button data="yes" style="success">Да</button> и <button url="https://e.com">ссылка</button>`
	got := stripButtonMarkup(in)
	assert.Equal(t, "Вопрос Да и ссылка", got)
}

func TestStripButtonMarkup_NoTagsUnchanged(t *testing.T) {
	in := "без тегов"
	assert.Equal(t, in, stripButtonMarkup(in))
}

func TestSend_ButtonMarkup_RichPathConvertsToTGTags(t *testing.T) {
	var body map[string]any
	ch := richTestChannel(t, &stubCaller{
		callFn: func(_ context.Context, u string, data *ta.RequestData) (*ta.Response, error) {
			require.Contains(t, u, "sendRichMessage")
			_ = json.Unmarshal(data.BodyRaw, &body)
			return okResponse(1), nil
		},
	})
	_, err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:  "1",
		Content: "Подтверждаем?\n<button data=\"order_yes\" style=\"success\">Да</button> <button data=\"order_no\" style=\"danger\">Нет</button>",
	})
	require.NoError(t, err)
	rm, ok := body["rich_message"].(map[string]any)
	require.True(t, ok, "rich_message should be present")
	md, _ := rm["markdown"].(string)
	assert.True(t, strings.Contains(md, "<tg-button-row>"), "markdown should contain tg-button-row, got: %s", md)
	assert.True(t, strings.Contains(md, `data="order_yes"`))
	assert.NotContains(t, md, "<button")
}

func TestSend_ButtonMarkup_LegacyPathStrips(t *testing.T) {
	var bodies []string
	ch := richTestChannel(t, &stubCaller{
		callFn: func(_ context.Context, u string, data *ta.RequestData) (*ta.Response, error) {
			bodies = append(bodies, string(data.BodyRaw))
			return okResponse(1), nil
		},
	})
	// Disable rich rendering to force the legacy path.
	off := false
	ch.tgCfg.RichFormat = &off
	_, err := ch.Send(context.Background(), bus.OutboundMessage{
		ChatID:  "1",
		Content: `Подтверждаем? <button data="order_yes" style="success">Да</button>`,
	})
	require.NoError(t, err)
	require.NotEmpty(t, bodies)
	for _, b := range bodies {
		assert.NotContains(t, b, "<button")
		assert.NotContains(t, b, "tg-button")
	}
	assert.True(t, strings.Contains(bodies[0], "Да"), "label should survive stripping: %s", bodies[0])
}

// The placeholder "Thinking..." message is edited into the final response via
// EditMessage. Telegram's rich parser drops <button> elements (and their
// labels), so the edit path must convert markup just like Send does.
func TestEditMessage_ButtonMarkup_RichPathConverts(t *testing.T) {
	var body map[string]any
	ch := richTestChannel(t, &stubCaller{
		callFn: func(_ context.Context, u string, data *ta.RequestData) (*ta.Response, error) {
			require.Contains(t, u, "editMessageText")
			_ = json.Unmarshal(data.BodyRaw, &body)
			return okResponse(1), nil
		},
	})
	err := ch.EditMessage(context.Background(), "1", "42",
		"Подтверждаем?\n<button data=\"order_yes\" style=\"success\">Да</button> <button data=\"order_no\" style=\"danger\">Нет</button>")
	require.NoError(t, err)
	rm, ok := body["rich_message"].(map[string]any)
	require.True(t, ok, "rich_message should be present, got: %v", body)
	md, _ := rm["markdown"].(string)
	assert.True(t, strings.Contains(md, "<tg-button-row>"), "markdown should contain tg-button-row, got: %s", md)
	assert.True(t, strings.Contains(md, `data="order_yes"`))
	assert.NotContains(t, md, "<button")
}

func TestEditMessage_ButtonMarkup_LegacyPathStrips(t *testing.T) {
	var bodies []string
	ch := richTestChannel(t, &stubCaller{
		callFn: func(_ context.Context, u string, data *ta.RequestData) (*ta.Response, error) {
			bodies = append(bodies, string(data.BodyRaw))
			return okResponse(1), nil
		},
	})
	off := false
	ch.tgCfg.RichFormat = &off
	err := ch.EditMessage(context.Background(), "1", "42",
		`Подтверждаем? <button data="order_yes" style="success">Да</button>`)
	require.NoError(t, err)
	require.NotEmpty(t, bodies)
	for _, b := range bodies {
		assert.NotContains(t, b, "<button")
		assert.NotContains(t, b, "tg-button")
	}
	assert.True(t, strings.Contains(bodies[0], "Да"), "label should survive stripping: %s", bodies[0])
}

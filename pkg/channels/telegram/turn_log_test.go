package telegram

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mymmrac/telego"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/config"
)

func TestRenderTurnLogRichToolBlock(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{
			Kind: channels.TurnLogSegmentTools,
			Tools: []channels.TurnLogTool{
				{Name: "rostics_api", Arguments: "double"},
			},
		},
	}
	got := renderTurnLogRich(segments, "")
	if !strings.Contains(got, "<details>") || !strings.Contains(got, "</details>") {
		t.Fatalf("tool block must be a <details> block, got %q", got)
	}
	if !strings.Contains(got, "<summary>Used 1 tool</summary>") {
		t.Fatalf("summary wrong, got %q", got)
	}
	if !strings.Contains(got, "• ***rostics\\_api*** `double`") {
		t.Fatalf("tool line must be a bullet with bold-italic name and monospace content, got %q", got)
	}
	if strings.Contains(got, "🔧") {
		t.Fatalf("tool lines must not carry emojis, got %q", got)
	}
}

func TestRenderTurnLogRichGroupsConsecutiveToolSegments(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "web_search"}}},
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "memory", Arguments: "запись"}}},
	}
	got := renderTurnLogRich(segments, "")
	if strings.Count(got, "<details>") != 1 {
		t.Fatalf("consecutive tool segments must merge into one block, got %q", got)
	}
	if !strings.Contains(got, "<summary>Used 2 tools</summary>") {
		t.Fatalf("summary count wrong, got %q", got)
	}
	if !strings.Contains(got, "• ***web\\_search***\n\n• ***memory*** `запись`") {
		t.Fatalf("entries must be one per line, got %q", got)
	}
}

func TestRenderTurnLogRichNarrationBetweenBlocks(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "a"}}},
		{Kind: channels.TurnLogSegmentText, Text: "Нашёл три комбо."},
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "b"}}},
	}
	got := renderTurnLogRich(segments, "")
	if strings.Count(got, "<details>") != 2 {
		t.Fatalf("narration must separate tool blocks, got %q", got)
	}
	if !strings.Contains(got, "Нашёл три комбо.") {
		t.Fatalf("narration missing, got %q", got)
	}
}

func TestRenderTurnLogRichFinalButtons(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{
			Kind:  channels.TurnLogSegmentText,
			Text:  "Готово!\n<button data=\"order\" style=\"success\">Заказать</button>",
			Final: true,
		},
	}
	got := renderTurnLogRich(segments, "")
	if !strings.HasPrefix(got, "Готово!") {
		t.Fatalf("final segment must start with the plain answer text, got %q", got)
	}
	if strings.Contains(got, "✅") {
		t.Fatalf("final segment must not carry a ✅ prefix, got %q", got)
	}
	if strings.Contains(got, "<button") {
		t.Fatalf("button markup must be converted, got %q", got)
	}
	if !strings.Contains(got, "<tg-button-row>") || !strings.Contains(got, "tg-button") {
		t.Fatalf("converted buttons missing, got %q", got)
	}
}

func TestRenderTurnLogRichEscapesMarkdownInToolLines(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "we*ird", Arguments: "a*b_c`d"}}},
	}
	got := renderTurnLogRich(segments, "")
	// The name is escaped inside the bold-italic span; content with a backtick
	// cannot live in a code span, so it falls back to escaped plain text.
	if !strings.Contains(got, "• ***we\\*ird*** a\\*b\\_c\\`d") {
		t.Fatalf("markdown-significant characters must be escaped, got %q", got)
	}
}

func TestRenderTurnLogRichFlattensMultilineContent(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "exec", Arguments: "cd /x &&\nls"}}},
	}
	got := renderTurnLogRich(segments, "")
	if !strings.Contains(got, "• ***exec*** `cd /x &&␊ls`") {
		t.Fatalf("newlines must flatten inside the code span, got %q", got)
	}
}

func TestRenderTurnLogRichTruncatesLongDescriptions(t *testing.T) {
	long := strings.Repeat("д", maxTurnLogToolLineRunes+100)
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "tool", Arguments: long}}},
	}
	got := renderTurnLogRich(segments, "")
	if !strings.Contains(got, "…") {
		t.Fatalf("long description must be truncated with ellipsis, got %q", got)
	}
	if len([]rune(got)) > 600 {
		t.Fatalf("rendered block too long: %d runes", len([]rune(got)))
	}
}

func TestRenderTurnLogPlain(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "a", Arguments: "idx=1"}}},
		{Kind: channels.TurnLogSegmentText, Text: "озвучка"},
		{
			Kind:  channels.TurnLogSegmentText,
			Text:  "ответ\n<button data=\"x\">Кнопка</button>",
			Final: true,
		},
	}
	got := renderTurnLogPlain(segments, "")
	if !strings.Contains(got, "Used 1 tool") {
		t.Fatalf("plain summary missing, got %q", got)
	}
	if !strings.Contains(got, "  a — idx=1") {
		t.Fatalf("plain tool line missing, got %q", got)
	}
	if !strings.Contains(got, "ответ") {
		t.Fatalf("plain final missing, got %q", got)
	}
	if strings.Contains(got, "✅") {
		t.Fatalf("plain final must not carry a ✅ prefix, got %q", got)
	}
	if strings.Contains(got, "<button") {
		t.Fatalf("plain final must strip button markup, got %q", got)
	}
	if !strings.Contains(got, "Кнопка") {
		t.Fatalf("button label must survive stripping, got %q", got)
	}
}

func TestRenderTurnLogEmpty(t *testing.T) {
	if got := renderTurnLogRich(nil, "Working footer"); got != "" {
		t.Fatalf("empty segments must render empty even with footer, got %q", got)
	}
	if got := renderTurnLogPlain([]channels.TurnLogSegment{{Kind: channels.TurnLogSegmentTools}}, "Working footer"); got != "" {
		t.Fatalf("empty tool segment must render empty, got %q", got)
	}
}

func TestRenderTurnLogRichWorkingFooter(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "rostics_api"}}},
		{Kind: channels.TurnLogSegmentText, Text: "Смотрю меню…"},
	}
	footer := `<tg-emoji emoji-id="5258501672228897250">🤍</tg-emoji> Working`
	got := renderTurnLogRich(segments, footer)
	if !strings.HasSuffix(got, footer) {
		t.Fatalf("working footer must close the log, got %q", got)
	}
	if strings.Count(got, "Working") != 1 {
		t.Fatalf("footer must appear exactly once, got %q", got)
	}
	// The emoji must come before the label.
	if !strings.Contains(got, `</tg-emoji> Working`) {
		t.Fatalf("emoji must precede the Working label, got %q", got)
	}
}

func TestRenderTurnLogRichWorkingFooterHiddenOnFinal(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "a"}}},
		{Kind: channels.TurnLogSegmentText, Text: "Готово!", Final: true},
	}
	got := renderTurnLogRich(segments, "Working 🤍")
	if strings.Contains(got, "Working") {
		t.Fatalf("footer must hide once the final answer arrives, got %q", got)
	}
}

// A turn that ends with handled tool delivery (send_file) has no final text;
// the agent publishes an empty final segment purely as the finalization
// signal. It must hide the Working footer and not render a stray paragraph.
func TestRenderTurnLogRichEmptyFinalHidesFooterWithoutParagraph(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentTools, Tools: []channels.TurnLogTool{{Name: "send_file"}}},
		{Kind: channels.TurnLogSegmentText, Text: "", Final: true},
	}
	got := renderTurnLogRich(segments, "Working 🤍")
	if strings.Contains(got, "Working") {
		t.Fatalf("footer must hide on empty final, got %q", got)
	}
	if strings.Contains(got, "✅") {
		t.Fatalf("empty final must not render a ✅ paragraph, got %q", got)
	}
}

func TestRenderTurnLogPlainWorkingFooter(t *testing.T) {
	segments := []channels.TurnLogSegment{
		{Kind: channels.TurnLogSegmentText, Text: "думаю…"},
	}
	got := renderTurnLogPlain(segments, "Working 🖤")
	if !strings.HasSuffix(got, "Working 🖤") {
		t.Fatalf("plain footer must close the log, got %q", got)
	}
	withFinal := append(segments, channels.TurnLogSegment{Kind: channels.TurnLogSegmentText, Text: "ок", Final: true})
	if got := renderTurnLogPlain(withFinal, "Working 🖤"); strings.Contains(got, "Working") {
		t.Fatalf("plain footer must hide on final, got %q", got)
	}
}

func TestWorkingEmojiIDsMode(t *testing.T) {
	ch := &TelegramChannel{
		tgCfg: &config.TelegramSettings{
			WorkingEmoji: config.WorkingEmojiConfig{IDs: []string{"111", "222", "  ", "333"}},
		},
	}
	if !ch.initWorkingEmojiPool() {
		t.Fatal("initWorkingEmojiPool must report IDs mode")
	}
	if !ch.workingEmojiConfigured() {
		t.Fatal("IDs must count as configured")
	}
	seen := map[string]bool{"111": true, "222": true, "333": true}
	for i := 0; i < 30; i++ {
		e := ch.pickWorkingEmoji()
		if !seen[e.ID] {
			t.Fatalf("pick returned unknown entry %+v", e)
		}
		if e.Alt == "" {
			t.Fatal("IDs-mode entries must carry the default alt")
		}
	}
	// Unconfigured channel: empty pick, no footer.
	bare := &TelegramChannel{}
	if e := bare.pickWorkingEmoji(); e.ID != "" || e.Alt != "" {
		t.Fatalf("unconfigured channel must pick nothing, got %+v", e)
	}
	if workingFooterPlain(workingEmoji{}) != "" {
		t.Fatal("plain footer must be empty when nothing is configured")
	}
	if bare.workingEmojiConfigured() {
		t.Fatal("bare channel must not report configured")
	}
}

func TestWorkingStopButtonRichFormat(t *testing.T) {
	got := workingStopButtonRich(workingEmoji{ID: "123", Alt: "🌟"})
	want := `<tg-button-row align="left"><tg-button type="callback_data" data="/stop" style="danger"><tg-emoji emoji-id="123">🌟</tg-emoji> Стоп</tg-button></tg-button-row>`
	if got != want {
		t.Fatalf("stop button format wrong (emoji must come first), got %q", got)
	}
	if got := workingStopButtonRich(workingEmoji{}); got != `<tg-button-row align="left"><tg-button type="callback_data" data="/stop" style="danger">Стоп</tg-button></tg-button-row>` {
		t.Fatalf("empty entry must yield a text-only stop button, got %q", got)
	}
	if workingStopButtonRich(workingEmoji{ID: "123"}) != `<tg-button-row align="left"><tg-button type="callback_data" data="/stop" style="danger"><tg-emoji emoji-id="123">🖤</tg-emoji> Стоп</tg-button></tg-button-row>` {
		t.Fatal("missing alt must fall back to default")
	}
	if got := workingFooterPlain(workingEmoji{ID: "123", Alt: "🦋"}); got != "🦋 Working" {
		t.Fatalf("plain footer wrong, got %q", got)
	}
}

// testBotToken satisfies telego's ^\d+:[\w-]{35}$ token format.
const testBotToken = "123:" + "ABCdef0123456789_-ABCdef0123456789x"

func TestWorkingEmojiSettingsDecode(t *testing.T) {
	var s config.TelegramSettings
	raw := config.RawNode(`{"working_emoji":{"set":"blackwhiteqq_by_emsetbot"},"use_markdown_v2":false}`)
	if err := raw.Decode(&s); err != nil {
		t.Fatalf("telegram settings decode: %v", err)
	}
	if s.WorkingEmoji.Set != "blackwhiteqq_by_emsetbot" {
		t.Fatalf("set not decoded: %+v", s.WorkingEmoji)
	}
	// IDs mode decode
	var s2 config.TelegramSettings
	rawIDs := config.RawNode(`{"working_emoji":{"ids":["1","2"]}}`)
	if err := rawIDs.Decode(&s2); err != nil {
		t.Fatalf("ids decode: %v", err)
	}
	if len(s2.WorkingEmoji.IDs) != 2 || s2.WorkingEmoji.IDs[0] != "1" {
		t.Fatalf("ids not decoded: %+v", s2.WorkingEmoji)
	}
}

func TestFetchWorkingEmojiSet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot"+testBotToken+"/getStickerSet" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"result":{"name":"pack","title":"t","stickers":[`+
			`{"custom_emoji_id":"111","emoji":"🖤"},`+
			`{"custom_emoji_id":"222","emoji":""},`+
			`{"emoji":"🌟"}`+
			`]}}`)
	}))
	defer srv.Close()

	ch := newWorkingTestChannel(t, srv.URL)
	pool, err := ch.fetchWorkingEmojiSet(context.Background(), "pack")
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if len(pool) != 2 {
		t.Fatalf("expected 2 members (ids only), got %d: %+v", len(pool), pool)
	}
	if pool[0].Alt != "🖤" || pool[1].Alt != defaultWorkingAlt {
		t.Fatalf("alt handling wrong: %+v", pool)
	}
}

func TestFetchWorkingEmojiSetFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"STICKERSET_INVALID"}`)
	}))
	defer srv.Close()

	ch := newWorkingTestChannel(t, srv.URL)
	if _, err := ch.fetchWorkingEmojiSet(context.Background(), "bad"); err == nil {
		t.Fatal("failed API call must return error")
	}
}

func newWorkingTestChannel(t *testing.T, baseURL string) *TelegramChannel {
	t.Helper()
	bot, err := telego.NewBot(testBotToken)
	if err != nil {
		t.Fatalf("test bot: %v", err)
	}
	return &TelegramChannel{
		bot:   bot,
		tgCfg: &config.TelegramSettings{BaseURL: baseURL},
	}
}

func TestFoldTgEmojiTags(t *testing.T) {
	in := `text Working <tg-emoji emoji-id="5980787993139481991">🔺</tg-emoji> end`
	if got := foldTgEmojiTags(in); got != "text Working 🔺 end" {
		t.Fatalf("fold wrong, got %q", got)
	}
	if got := foldTgEmojiTags("plain"); got != "plain" {
		t.Fatalf("no-op fold wrong, got %q", got)
	}
}

// Compile-time check: TelegramChannel implements the turn-log channel interface.
var _ channels.TurnLogCapableChannel = (*TelegramChannel)(nil)

package telegram

import (
	"context"
	"testing"
	"time"

	"github.com/mymmrac/telego"
	ta "github.com/mymmrac/telego/telegoapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func richTestPlain(s string) *telego.RichTextPlain {
	p := telego.RichTextPlain(s)
	return &p
}

func TestRichToMarkdown_BasicBlocks(t *testing.T) {
	rm := &telego.RichMessage{
		Blocks: []telego.RichBlock{
			&telego.RichBlockParagraph{
				Type: "paragraph",
				Text: &telego.RichTextList{richTestPlain("hello "), &telego.RichTextBold{Type: "bold", Text: richTestPlain("bold")}},
			},
			&telego.RichBlockSectionHeading{Type: "heading", Size: 2, Text: richTestPlain("Menu")},
			&telego.RichBlockList{
				Type: "list",
				Items: []telego.RichBlockListItem{
					{Label: "•", Blocks: []telego.RichBlock{&telego.RichBlockParagraph{Type: "paragraph", Text: richTestPlain("item one")}}},
					{Label: "•", Blocks: []telego.RichBlock{&telego.RichBlockParagraph{Type: "paragraph", Text: richTestPlain("item two")}}},
				},
			},
			&telego.RichBlockDivider{Type: "divider"},
			&telego.RichBlockPreformatted{Type: "pre", Language: "go", Text: richTestPlain("fmt.Println(1)")},
		},
	}

	got := richToMarkdown(rm)
	assert.Contains(t, got, "hello **bold**")
	assert.Contains(t, got, "## Menu")
	assert.Contains(t, got, "- item one\n- item two")
	assert.Contains(t, got, "---")
	assert.Contains(t, got, "```go\nfmt.Println(1)\n```")
}

func TestRichToMarkdown_QuoteTableDetails(t *testing.T) {
	rm := &telego.RichMessage{
		Blocks: []telego.RichBlock{
			&telego.RichBlockBlockQuotation{
				Type:   "blockquote",
				Blocks: []telego.RichBlock{&telego.RichBlockParagraph{Type: "paragraph", Text: richTestPlain("quoted line")}},
			},
			&telego.RichBlockTable{
				Type: "table",
				Cells: [][]telego.RichBlockTableCell{
					{{Text: richTestPlain("Dish"), IsHeader: true}, {Text: richTestPlain("Price")}},
					{{Text: richTestPlain("Soup")}, {Text: richTestPlain("100 ₽")}},
				},
			},
			&telego.RichBlockDetails{
				Type:    "details",
				Summary: richTestPlain("More"),
				Blocks:  []telego.RichBlock{&telego.RichBlockParagraph{Type: "paragraph", Text: richTestPlain("hidden text")}},
			},
		},
	}

	got := richToMarkdown(rm)
	assert.Contains(t, got, "> quoted line")
	assert.Contains(t, got, "| Dish | Price |\n| --- | --- |\n| Soup | 100 ₽ |")
	assert.Contains(t, got, "**More**\nhidden text")
}

func TestRichToMarkdown_InlineSpans(t *testing.T) {
	rm := &telego.RichMessage{
		Blocks: []telego.RichBlock{
			&telego.RichBlockParagraph{
				Type: "paragraph",
				Text: &telego.RichTextList{
					richTestPlain("see "),
					&telego.RichTextURL{Type: "url", Text: richTestPlain("site"), URL: "https://example.com"},
					richTestPlain(" and "),
					&telego.RichTextMention{Type: "mention", Text: richTestPlain("user"), Username: "vasya"},
					richTestPlain(" code "),
					&telego.RichTextCode{Type: "code", Text: richTestPlain("x=1")},
					richTestPlain(" del "),
					&telego.RichTextStrikethrough{Type: "strikethrough", Text: richTestPlain("old")},
				},
			},
		},
	}

	got := richToMarkdown(rm)
	assert.Equal(t, "see [site](https://example.com) and @vasya code `x=1` del ~~old~~", got)
}

func TestRichToMarkdown_NilAndEmpty(t *testing.T) {
	assert.Equal(t, "", richToMarkdown(nil))
	assert.Equal(t, "", richToMarkdown(&telego.RichMessage{}))
}

func TestHandleMessages_RichMessageInbound(t *testing.T) {
	caller := &stubCaller{
		callFn: func(ctx context.Context, url string, data *ta.RequestData) (*ta.Response, error) {
			return successResponse(t), nil
		},
	}
	messageBus, ch := newCallbackTestChannel(t, caller)

	richMsg := &telego.Message{
		MessageID: 102,
		From:      &telego.User{ID: 789, FirstName: "User", Username: "user"},
		Chat:      telego.Chat{ID: 12345, Type: "private"},
		RichMessage: &telego.RichMessage{
			Blocks: []telego.RichBlock{
				&telego.RichBlockParagraph{Type: "paragraph", Text: richTestPlain("forwarded menu")},
				&telego.RichBlockList{
					Type: "list",
					Items: []telego.RichBlockListItem{
						{Label: "•", Blocks: []telego.RichBlock{&telego.RichBlockParagraph{Type: "paragraph", Text: richTestPlain("borsch")}}},
					},
				},
			},
		},
	}

	err := ch.handleMessages(context.Background(), []*telego.Message{richMsg})
	require.NoError(t, err)

	select {
	case inbound := <-messageBus.InboundChan():
		assert.Contains(t, inbound.Content, "forwarded menu")
		assert.Contains(t, inbound.Content, "- borsch")
		assert.Equal(t, "12345", inbound.ChatID)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound rich message")
	}
}

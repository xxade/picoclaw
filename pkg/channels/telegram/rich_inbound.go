package telegram

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/mymmrac/telego"
)

// Incoming rich messages (Bot API 10.1+): when a user forwards or sends a
// rich-formatted message, Telegram delivers it as structured blocks instead
// of plain text (Message.Text is empty, Message.RichMessage is populated).
// The helpers here flatten those blocks back into GFM markdown so the agent
// sees the same content a human sees.

// richToMarkdown flattens a rich message into GFM markdown. Returns "" for
// nil or empty messages.
func richToMarkdown(rm *telego.RichMessage) string {
	if rm == nil {
		return ""
	}
	return strings.TrimRight(richBlocksToMarkdown(rm.Blocks, ""), "\n")
}

// richBlocksToMarkdown renders a list of rich blocks. indent is prepended to
// the first line of each block (used for list items and nesting).
func richBlocksToMarkdown(blocks []telego.RichBlock, indent string) string {
	var sb strings.Builder
	for _, b := range blocks {
		switch blk := b.(type) {
		case *telego.RichBlockParagraph:
			sb.WriteString(indent)
			sb.WriteString(richTextToMarkdown(blk.Text))
			sb.WriteString("\n\n")
		case *telego.RichBlockSectionHeading:
			size := blk.Size
			if size < 1 || size > 6 {
				size = 2
			}
			sb.WriteString(indent + strings.Repeat("#", size) + " " +
				strings.TrimSpace(richTextToMarkdown(blk.Text)) + "\n\n")
		case *telego.RichBlockPreformatted:
			body := strings.TrimRight(richTextToMarkdown(blk.Text), "\n")
			sb.WriteString(indent + "```" + blk.Language + "\n" + body + "\n```\n\n")
		case *telego.RichBlockFooter:
			sb.WriteString(indent + richTextToMarkdown(blk.Text) + "\n\n")
		case *telego.RichBlockDivider:
			sb.WriteString("---\n\n")
		case *telego.RichBlockMathematicalExpression:
			sb.WriteString(indent + "$" + blk.Expression + "$\n\n")
		case *telego.RichBlockAnchor:
			// Anchors are invisible navigation markers; nothing to render.
		case *telego.RichBlockList:
			richListToMarkdown(&sb, blk, indent)
		case *telego.RichBlockBlockQuotation:
			inner := strings.TrimRight(richBlocksToMarkdown(blk.Blocks, ""), "\n")
			for _, line := range strings.Split(inner, "\n") {
				sb.WriteString("> " + line + "\n")
			}
			if credit := strings.TrimSpace(richTextToMarkdown(blk.Credit)); credit != "" {
				sb.WriteString("> " + credit + "\n")
			}
			sb.WriteString("\n")
		case *telego.RichBlockPullQuotation:
			text := strings.TrimSpace(richTextToMarkdown(blk.Text))
			sb.WriteString("> " + strings.ReplaceAll(text, "\n", "\n> ") + "\n\n")
		case *telego.RichBlockTable:
			richTableToMarkdown(&sb, blk)
		case *telego.RichBlockDetails:
			summary := strings.TrimSpace(richTextToMarkdown(blk.Summary))
			if summary != "" {
				sb.WriteString(indent + "**" + summary + "**\n")
			}
			inner := strings.TrimRight(richBlocksToMarkdown(blk.Blocks, indent), "\n")
			if inner != "" {
				sb.WriteString(inner + "\n")
			}
			sb.WriteString("\n")
		case *telego.RichBlockPhoto, *telego.RichBlockVideo, *telego.RichBlockAnimation,
			*telego.RichBlockAudio, *telego.RichBlockVoiceNote,
			*telego.RichBlockCollage, *telego.RichBlockSlideshow, *telego.RichBlockMap:
			sb.WriteString(indent + "[media]\n\n")
		case *telego.RichBlockThinking:
			// Internal reasoning block; never shown to the agent.
		default:
			// Unknown block types are ignored rather than failing the whole
			// message.
		}
	}
	return sb.String()
}

func richListToMarkdown(sb *strings.Builder, blk *telego.RichBlockList, indent string) {
	ordered := false
	for _, item := range blk.Items {
		if item.Value > 0 || item.Type != "" {
			ordered = true
			break
		}
	}
	for idx, item := range blk.Items {
		prefix := indent
		switch {
		case item.HasCheckbox:
			if item.IsChecked {
				prefix += "- [x] "
			} else {
				prefix += "- [ ] "
			}
		case ordered:
			num := item.Value
			if num <= 0 {
				num = idx + 1
			}
			prefix += fmt.Sprintf("%d. ", num)
		default:
			prefix += "- "
		}
		itemMD := strings.TrimRight(richBlocksToMarkdown(item.Blocks, ""), "\n")
		itemMD = strings.ReplaceAll(itemMD, "\n", "\n"+indent+"  ")
		sb.WriteString(prefix + itemMD + "\n")
	}
	sb.WriteString("\n")
}

func richTableToMarkdown(sb *strings.Builder, blk *telego.RichBlockTable) {
	for r, row := range blk.Cells {
		var cells []string
		for _, cell := range row {
			text := strings.TrimRight(richTextToMarkdown(cell.Text), "\n")
			text = strings.ReplaceAll(text, "\n", " ")
			cells = append(cells, text)
		}
		sb.WriteString("| " + strings.Join(cells, " | ") + " |\n")
		if r == 0 && len(cells) > 0 {
			sep := make([]string, len(cells))
			for i := range sep {
				sep[i] = "---"
			}
			sb.WriteString("| " + strings.Join(sep, " | ") + " |\n")
		}
	}
	if caption := strings.TrimSpace(richTextToMarkdown(blk.Caption)); caption != "" {
		sb.WriteString(caption + "\n")
	}
	sb.WriteString("\n")
}

// richTextToMarkdown renders inline rich text (plain strings, styled spans,
// lists of spans) as GFM markdown.
func richTextToMarkdown(t telego.RichText) string {
	switch v := t.(type) {
	case nil:
		return ""
	case *telego.RichTextPlain:
		if v == nil {
			return ""
		}
		return string(*v)
	case *telego.RichTextList:
		if v == nil {
			return ""
		}
		var sb strings.Builder
		for _, item := range *v {
			sb.WriteString(richTextToMarkdown(item))
		}
		return sb.String()
	case *telego.RichTextBold:
		return wrapRichText("**", v.Text)
	case *telego.RichTextItalic:
		return wrapRichText("*", v.Text)
	case *telego.RichTextUnderline:
		return wrapRichText("__", v.Text)
	case *telego.RichTextStrikethrough:
		return wrapRichText("~~", v.Text)
	case *telego.RichTextSpoiler:
		return wrapRichText("||", v.Text)
	case *telego.RichTextSubscript:
		return wrapRichText("~", v.Text)
	case *telego.RichTextSuperscript:
		return wrapRichText("^", v.Text)
	case *telego.RichTextMarked:
		return wrapRichText("==", v.Text)
	case *telego.RichTextCode:
		return wrapRichText("`", v.Text)
	case *telego.RichTextURL:
		text := strings.TrimSpace(richTextToMarkdown(v.Text))
		if text == "" {
			text = v.URL
		}
		return "[" + text + "](" + v.URL + ")"
	case *telego.RichTextMention:
		if v.Username != "" {
			return "@" + v.Username
		}
		return richTextToMarkdown(v.Text)
	case *telego.RichTextHashtag:
		if v.Hashtag != "" {
			return v.Hashtag
		}
		return richTextToMarkdown(v.Text)
	case *telego.RichTextBotCommand:
		if v.BotCommand != "" {
			return "/" + v.BotCommand
		}
		return richTextToMarkdown(v.Text)
	case *telego.RichTextCustomEmoji:
		return v.AlternativeText
	case *telego.RichTextDateTime:
		return richTextToMarkdown(v.Text)
	case *telego.RichTextTextMention:
		if text := strings.TrimSpace(richTextToMarkdown(v.Text)); text != "" {
			return text
		}
		if v.User.Username != "" {
			return "@" + v.User.Username
		}
		return ""
	default:
		return richTextViaReflection(t)
	}
}

func wrapRichText(marker string, inner telego.RichText) string {
	text := richTextToMarkdown(inner)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return marker + text + marker
}

// richTextViaReflection is a best-effort fallback for span types not handled
// explicitly above: if the value exposes a Text field of type RichText, its
// content is rendered; otherwise the span contributes nothing.
func richTextViaReflection(t telego.RichText) string {
	rv := reflect.ValueOf(t)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return ""
	}
	textField := rv.FieldByName("Text")
	if !textField.IsValid() {
		return ""
	}
	if inner, ok := textField.Interface().(telego.RichText); ok {
		return richTextToMarkdown(inner)
	}
	return ""
}

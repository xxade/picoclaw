package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// Turn log (growing message): on channels that support it, a turn's tool
// feedback, narration, and final answer accumulate into a single message that
// grows by editing. This file implements channels.TurnLogCapableChannel for
// Telegram:
//
//   - tool calls render as collapsible <details> blocks ("Used N tool(s)")
//     with each call as a bulleted list entry: the tool name in bold italics
//     and its content in monospace inline code (no JSON wrapper, no emojis),
//   - narration renders as plain paragraphs,
//   - the final answer renders as a plain paragraph with native tg-button-row
//     buttons,
//   - the "Thinking…" placeholder is replaced by the first flush (the manager
//     adopts it as the log's message).

// maxTurnLogToolLineRunes caps a single tool line (name + arguments) so one
// verbose call cannot dominate the collapsible block.
const maxTurnLogToolLineRunes = 200

// RenderTurnLog implements channels.TurnLogRenderer. Rich markdown is
// preferred (native <details>, italics, tg-button-row); when the rich
// renderer is disabled the segments degrade to plain text lines. While no
// final answer has arrived yet, a "Working" line with a random custom emoji
// (from the configured working_emoji set/ids) closes the log.
// Labeled sessions (cron runs) get a monospace session tag «• Name #id» at the
// very top of the log, so the user can see which session a message belongs to.
func (c *TelegramChannel) RenderTurnLog(segments []channels.TurnLogSegment) string {
	tag := c.sessionTagForSegments(segments)
	working := c.pickWorkingEmoji()
	var body string
	if c.richEnabled() {
		body = renderTurnLogRich(segments, workingStopButtonRich(working))
	} else {
		body = renderTurnLogPlain(segments, workingFooterPlain(working))
	}
	if tag != "" && body != "" {
		return tag + "\n\n" + body
	}
	return body
}

// TurnLogSend implements channels.TurnLogCapableChannel: sends a new turn log
// message, preferring the rich renderer with a legacy fallback.
func (c *TelegramChannel) TurnLogSend(
	ctx context.Context,
	chatID string,
	content string,
) (string, error) {
	id, threadID, err := resolveTelegramOutboundTarget(chatID, nil)
	if err != nil {
		return "", fmt.Errorf("invalid chat ID %s: %w", chatID, channels.ErrSendFailed)
	}
	useMarkdownV2 := c.tgCfg.UseMarkdownV2
	tableMode, tableMaxWidth := c.tableRenderOpts()

	if c.richEnabled() && !richContentUnsupported(content) {
		msgID, err := c.sendRichText(ctx, id, threadID, content, "")
		if err == nil {
			c.noteOutboundButtons(telegramChatKey(id, threadID), msgID, content)
			return strconv.Itoa(msgID), nil
		}
		if !richParseFailure(err) {
			return "", fmt.Errorf("telegram turn log send: %w", channels.ErrTemporary)
		}
		logger.WarnCF("telegram", "rich turn log send rejected, falling back to legacy parsing", map[string]any{
			"error": err.Error(),
		})
	}

	msgID, err := c.sendChunk(ctx, sendChunkParams{
		chatID:        id,
		threadID:      threadID,
		content:       parseContentWithTables(content, useMarkdownV2, tableMode, tableMaxWidth),
		mdFallback:    content,
		useMarkdownV2: useMarkdownV2,
	})
	if err != nil {
		return "", fmt.Errorf("telegram turn log send: %w", channels.ErrTemporary)
	}
	return msgID, nil
}

// TurnLogEdit implements channels.TurnLogCapableChannel: edits the growing
// turn log message. EditMessage already handles the rich-first strategy, the
// legacy fallback, no-op edits ("message is not modified"), and post-connect
// error swallowing, so the rendered content passes through unchanged. When
// the message no longer exists (deleted by the user, etc.) the error is
// wrapped with ErrSendFailed so the turn log forgets the dead message and
// sends a fresh one instead of retrying the same edit forever.
func (c *TelegramChannel) TurnLogEdit(
	ctx context.Context,
	chatID string,
	messageID string,
	content string,
) error {
	err := c.EditMessage(ctx, chatID, messageID, content)
	if err != nil && isTurnLogMessageGone(err) {
		return fmt.Errorf("turn log message gone: %w: %w", channels.ErrSendFailed, err)
	}
	return err
}

// isTurnLogMessageGone reports whether err indicates the target message
// cannot be edited because it no longer exists.
func isTurnLogMessageGone(err error) bool {
	msg := err.Error()
	for _, marker := range []string{
		"message to delete not found",
		"message to edit not found",
		"message can't be edited",
		"MESSAGE_ID_INVALID",
		"chat not found",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// renderTurnLogRich renders segments as Bot API rich message markdown:
// consecutive tool segments merge into one collapsible block, narration and
// the final answer are plain paragraphs, the final answer's inline <button>
// markup becomes tg-button-row. workingFooter (a "Working" line with a custom
// emoji) closes the log while no final answer has arrived yet.
func renderTurnLogRich(segments []channels.TurnLogSegment, workingFooter string) string {
	var b strings.Builder
	i := 0
	for i < len(segments) {
		seg := segments[i]
		if seg.Kind == channels.TurnLogSegmentTools {
			tools := drainTurnLogTools(segments, &i)
			writeTurnLogRichBlock(&b, tools)
			continue
		}
		if text := strings.TrimSpace(seg.Text); text != "" {
			if seg.Final && strings.Contains(text, "<button") {
				text = convertButtonMarkupForRich(text)
			}
			b.WriteString(text)
			b.WriteString("\n\n")
		}
		i++
	}
	body := strings.TrimRight(b.String(), "\n")
	if body != "" && workingFooter != "" && !turnLogHasFinal(segments) {
		body += "\n\n" + workingFooter
	}
	return body
}

// renderTurnLogPlain renders segments without rich markdown: tool chains
// become a "Used N tool(s)" header with indented lines, the final answer's
// button markup degrades to plain labels.
func renderTurnLogPlain(segments []channels.TurnLogSegment, workingFooter string) string {
	var b strings.Builder
	i := 0
	for i < len(segments) {
		seg := segments[i]
		if seg.Kind == channels.TurnLogSegmentTools {
			tools := drainTurnLogTools(segments, &i)
			if len(tools) == 0 {
				continue
			}
			b.WriteString(turnLogToolsSummary(len(tools)))
			b.WriteString("\n")
			for _, tool := range tools {
				if line := formatTurnLogToolLine(tool); line != "" {
					b.WriteString("  ")
					b.WriteString(line)
					b.WriteString("\n")
				}
			}
			b.WriteString("\n")
			continue
		}
		if text := strings.TrimSpace(seg.Text); text != "" {
			if seg.Final && strings.Contains(text, "<button") {
				text = stripButtonMarkup(text)
			}
			b.WriteString(text)
			b.WriteString("\n\n")
		}
		i++
	}
	body := strings.TrimRight(b.String(), "\n")
	if body != "" && workingFooter != "" && !turnLogHasFinal(segments) {
		body += "\n\n" + workingFooter
	}
	return body
}

// turnLogHasFinal reports whether any segment carries the final answer (the
// Working indicator hides once the answer arrives).
func turnLogHasFinal(segments []channels.TurnLogSegment) bool {
	for _, seg := range segments {
		if seg.Final {
			return true
		}
	}
	return false
}

// drainTurnLogTools consumes the run of consecutive tool segments starting at
// *i and returns all their tool lines (which render as one collapsible block).
func drainTurnLogTools(segments []channels.TurnLogSegment, i *int) []channels.TurnLogTool {
	var tools []channels.TurnLogTool
	for *i < len(segments) && segments[*i].Kind == channels.TurnLogSegmentTools {
		tools = append(tools, segments[*i].Tools...)
		*i++
	}
	return tools
}

func writeTurnLogRichBlock(b *strings.Builder, tools []channels.TurnLogTool) {
	if len(tools) == 0 {
		return
	}
	b.WriteString("<details>\n<summary>")
	b.WriteString(turnLogToolsSummary(len(tools)))
	b.WriteString("</summary>\n\n")
	var lines []string
	for _, tool := range tools {
		if line := formatTurnLogToolRichLine(tool); line != "" {
			lines = append(lines, line)
		}
	}
	// Blank lines keep one call per line: rich markdown collapses single
	// newlines into spaces.
	b.WriteString(strings.Join(lines, "\n\n"))
	b.WriteString("\n\n</details>\n\n")
}

func turnLogToolsSummary(count int) string {
	if count == 1 {
		return "Used 1 tool"
	}
	return fmt.Sprintf("Used %d tools", count)
}

// formatTurnLogToolRichLine renders one tool call as a bulleted list entry:
// a bullet, the tool name in bold italics, and its content in monospace inline
// code. The JSON argument wrapper is gone — only the content itself is shown.
// The model's narration is never part of this line — it renders as its own
// paragraph between tool blocks.
func formatTurnLogToolRichLine(tool channels.TurnLogTool) string {
	name := strings.TrimSpace(tool.Name)
	content := capTurnLogToolContent(tool.Arguments)

	var namePart, contentPart string
	if name != "" {
		namePart = "***" + escapeTurnLogMarkdown(name) + "***"
	}
	if content != "" {
		if strings.Contains(content, "`") {
			// Backticks cannot be escaped inside an inline code span: fall
			// back to escaped plain text for such content.
			contentPart = escapeTurnLogMarkdown(content)
		} else {
			contentPart = "`" + content + "`"
		}
	}

	switch {
	case namePart != "" && contentPart != "":
		return "• " + namePart + " " + contentPart
	case namePart != "":
		return "• " + namePart
	default:
		return "• " + contentPart
	}
}

// capTurnLogToolContent caps the content of a tool line and flattens newlines
// so a multi-line command stays a single monospace span.
func capTurnLogToolContent(content string) string {
	content = strings.TrimSpace(content)
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\n", "␊")
	if r := []rune(content); len(r) > maxTurnLogToolLineRunes {
		content = strings.TrimSpace(string(r[:maxTurnLogToolLineRunes])) + "…"
	}
	return content
}

// formatTurnLogToolLine joins the tool name and its content with an em dash
// for the plain (non-rich) renderer.
func formatTurnLogToolLine(tool channels.TurnLogTool) string {
	line := strings.TrimSpace(tool.Name)
	args := capTurnLogToolContent(tool.Arguments)
	switch {
	case line != "" && args != "":
		line += " — " + args
	case args != "":
		line = args
	}
	return line
}

// escapeTurnLogMarkdown escapes markdown-significant characters so a tool name
// or argument value cannot break the surrounding italic span or start inline
// code / bold / italics inside it.
func escapeTurnLogMarkdown(line string) string {
	if !strings.ContainsAny(line, "\\*_`") {
		return line
	}
	line = strings.ReplaceAll(line, `\`, `\\`)
	line = strings.ReplaceAll(line, "*", `\*`)
	line = strings.ReplaceAll(line, "_", `\_`)
	return strings.ReplaceAll(line, "`", "\\`")
}

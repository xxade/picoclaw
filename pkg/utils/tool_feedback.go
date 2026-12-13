package utils

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const ToolFeedbackContinuationHint = "Continuing the current task."

func FormatArgsJSON(args map[string]any, prettyPrint, disableEscapeHTML bool) string {
	// Normalize nil to empty map for consistent output
	if args == nil {
		args = map[string]any{}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if prettyPrint {
		enc.SetIndent("", "  ")
	}
	if disableEscapeHTML {
		enc.SetEscapeHTML(false)
	}
	if err := enc.Encode(args); err != nil {
		// Fallback to fmt.Sprintf to preserve visibility of problematic args
		return fmt.Sprintf("%v", args)
	}
	return strings.TrimSpace(buf.String())
}

// FormatToolFeedbackMessage renders a tool feedback message for chat channels.
// It keeps the tool name on the first line for animation and can include both
// a human explanation and the serialized tool arguments in the body.
func FormatToolFeedbackMessage(toolName, explanation, argsPreview string) string {
	toolName = strings.TrimSpace(toolName)
	explanation = strings.TrimSpace(explanation)
	argsPreview = strings.TrimSpace(argsPreview)

	bodyLines := make([]string, 0, 2)
	if explanation != "" {
		bodyLines = append(bodyLines, explanation)
	}
	if argsPreview != "" {
		bodyLines = append(bodyLines, "```json\n"+argsPreview+"\n```")
	}
	body := strings.Join(bodyLines, "\n")

	if toolName == "" {
		return body
	}
	if body == "" {
		return fmt.Sprintf("\U0001f527 `%s`", toolName)
	}

	return fmt.Sprintf("\U0001f527 `%s`\n%s", toolName, body)
}

// maxToolArgValueRunes caps a single argument value in the compact rendering so
// one verbose argument (a file body, a long command) cannot swallow the line.
const maxToolArgValueRunes = 80

// FormatToolArgsCompact renders tool arguments as a single compact line:
// `key=value, key="string value"` (keys sorted for determinism). String values
// are quoted and capped at maxToolArgValueRunes; other values use compact JSON.
// The whole line is capped at maxRunes (rune count) with a trailing ellipsis.
// Empty args render as an empty string.
func FormatToolArgsCompact(args map[string]any, maxRunes int) string {
	if len(args) == 0 {
		return ""
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+formatToolArgValue(args[k]))
	}
	line := strings.Join(parts, ", ")
	if r := []rune(line); maxRunes > 0 && len(r) > maxRunes {
		line = strings.TrimSpace(string(r[:maxRunes])) + "…"
	}
	return line
}

func formatToolArgValue(v any) string {
	switch tv := v.(type) {
	case string:
		tv = capToolArgValue(tv)
		// Simple scalars stay bare; anything with whitespace, quotes, or
		// commas gets quoted so it reads as one token.
		if strings.ContainsAny(tv, " \t\r\n\",") {
			return quoteToolArgValue(tv)
		}
		return tv
	case float64, bool:
		// JSON scalars (the common case after unmarshaling): keep bare.
		return fmt.Sprintf("%v", tv)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return quoteToolArgValue(capToolArgValue(fmt.Sprintf("%v", v)))
		}
		return quoteToolArgValue(capToolArgValue(string(b)))
	}
}

// capToolArgValue caps a single argument value so one verbose value (a file
// body, a long command) cannot swallow the line.
func capToolArgValue(rendered string) string {
	if r := []rune(rendered); len(r) > maxToolArgValueRunes {
		return strings.TrimSpace(string(r[:maxToolArgValueRunes])) + "…"
	}
	return rendered
}

// quoteToolArgValue wraps a value in quotes so spaces, commas, and quotes stay
// readable as one token per argument.
func quoteToolArgValue(rendered string) string {
	return `"` + strings.ReplaceAll(rendered, `"`, `\"`) + `"`
}

// FitToolFeedbackMessage keeps tool feedback within a single outbound message.
// It preserves the first line when possible and truncates the explanation body
// instead of letting the message be split into multiple chunks.
func FitToolFeedbackMessage(content string, maxLen int) string {
	content = strings.TrimSpace(content)
	if content == "" || maxLen <= 0 {
		return ""
	}
	if len([]rune(content)) <= maxLen {
		return content
	}

	firstLine, rest, hasRest := strings.Cut(content, "\n")
	firstLine = strings.TrimSpace(firstLine)
	rest = strings.TrimSpace(rest)

	if !hasRest || rest == "" {
		return Truncate(firstLine, maxLen)
	}

	if len([]rune(firstLine)) >= maxLen {
		return Truncate(firstLine, maxLen)
	}

	remaining := maxLen - len([]rune(firstLine)) - 1
	if remaining <= 0 {
		return Truncate(firstLine, maxLen)
	}

	return firstLine + "\n" + Truncate(rest, remaining)
}

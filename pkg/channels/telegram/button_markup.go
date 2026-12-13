package telegram

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// Inline <button> markup ("buttons inside messages", Bot API 10.3): the model
// embeds buttons directly into its reply, e.g.
//
//	<button data="yes" style="success">Yes</button> <button data="no" style="danger">No</button>
//
// On the rich send path the tags are converted to Telegram's native
// <tg-button-row>/<tg-button> markup, which sendRichMessage parses into
// button blocks rendered inside the message bubble. On every other path
// (legacy HTML/MarkdownV2 pipeline, rich disabled, other channels) the tags
// degrade to their plain labels so no markup ever leaks to the user.
//
// Syntax rules:
//   - <button data="...">Label</button> — callback button; or <button url="...">Label</button> — link button.
//   - Buttons on the same line (separated only by whitespace) form one row;
//     each following line with buttons starts a new row.
//   - Optional style="primary|success|danger|link" and align="left|center|right"
//     (align on any button of a row sets the row alignment, first one wins).
//   - Invalid buttons (missing/both actions, oversized data, empty label)
//     degrade to their plain label text instead of failing the whole message.

const (
	markupMaxRows         = 10
	markupMaxButtonsRow   = 8
	markupMaxCallbackData = 64
)

var (
	markupButtonRe = regexp.MustCompile(`<button\b([^>]*)>([^<]*)</button>`)
	markupAttrRe   = regexp.MustCompile(`([A-Za-z_][\w-]*)\s*=\s*"([^"]*)"`)
)

type markupButton struct {
	label string
	data  string
	url   string
	style string
	align string
}

func parseMarkupAttrs(raw string) map[string]string {
	attrs := make(map[string]string)
	for _, m := range markupAttrRe.FindAllStringSubmatch(raw, -1) {
		attrs[strings.ToLower(m[1])] = strings.TrimSpace(m[2])
	}
	return attrs
}

// validMarkupURL reports whether raw is a URL Telegram will accept on a
// <tg-button type="url">. Telegram rejects the whole message with
// BUTTON_URL_INVALID for URLs containing apostrophes, quotes, whitespace, or
// without an http(s) scheme — buttons with such URLs degrade to plain labels
// instead of failing the message.
func validMarkupURL(raw string) bool {
	if raw == "" {
		return false
	}
	if strings.ContainsAny(raw, "'\"<>` \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

func parseMarkupButton(attrsRaw, labelRaw string) (markupButton, bool) {
	attrs := parseMarkupAttrs(attrsRaw)
	label := strings.TrimSpace(labelRaw)
	if label == "" {
		return markupButton{}, false
	}
	data := attrs["data"]
	url := attrs["url"]
	if (data == "") == (url == "") {
		// Exactly one of data/url is required.
		return markupButton{}, false
	}
	if len(data) > markupMaxCallbackData {
		return markupButton{}, false
	}
	if url != "" && !validMarkupURL(url) {
		return markupButton{}, false
	}
	style := strings.ToLower(attrs["style"])
	switch style {
	case "primary", "success", "danger", "link":
	default:
		style = ""
	}
	align := strings.ToLower(attrs["align"])
	switch align {
	case "left", "center", "right":
	default:
		align = ""
	}
	return markupButton{label: label, data: data, url: url, style: style, align: align}, true
}

func renderMarkupButton(b markupButton) string {
	var sb strings.Builder
	sb.WriteString("<tg-button")
	if b.url != "" {
		sb.WriteString(` type="url" url="` + html.EscapeString(b.url) + `"`)
	} else {
		sb.WriteString(` type="callback_data" data="` + html.EscapeString(b.data) + `"`)
	}
	if b.style != "" {
		sb.WriteString(` style="` + b.style + `"`)
	}
	sb.WriteString(">")
	sb.WriteString(html.EscapeString(b.label))
	sb.WriteString("</tg-button>")
	return sb.String()
}

func renderMarkupRow(buttons []markupButton, align string) string {
	var sb strings.Builder
	sb.WriteString("<tg-button-row")
	if align != "" {
		sb.WriteString(` align="` + align + `"`)
	}
	sb.WriteString(">")
	for _, b := range buttons {
		sb.WriteString(renderMarkupButton(b))
	}
	sb.WriteString("</tg-button-row>")
	return sb.String()
}

// convertButtonMarkupForRich rewrites <button> tags into Telegram-native
// <tg-button-row> markup. Text without button tags is returned unchanged.
func convertButtonMarkupForRich(text string) string {
	if !strings.Contains(text, "<button") {
		return text
	}
	lines := strings.Split(text, "\n")
	converted := make([]string, 0, len(lines))
	rows := 0
	for _, line := range lines {
		matches := markupButtonRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			converted = append(converted, line)
			continue
		}
		var sb strings.Builder
		pos := 0
		i := 0
		for i < len(matches) {
			// Group consecutive buttons separated only by whitespace into one row.
			j := i
			for j+1 < len(matches) &&
				strings.TrimSpace(line[matches[j][1]:matches[j+1][0]]) == "" {
				j++
			}
			sb.WriteString(line[pos:matches[i][0]])
			pos = matches[j][1]

			var row []markupButton
			align := ""
			for _, m := range matches[i : j+1] {
				b, ok := parseMarkupButton(line[m[2]:m[3]], line[m[4]:m[5]])
				if !ok {
					// Invalid buttons degrade to their plain label.
					sb.WriteString(strings.TrimSpace(line[m[4]:m[5]]))
					sb.WriteString(" ")
					continue
				}
				if align == "" {
					align = b.align
				}
				if rows < markupMaxRows && len(row) < markupMaxButtonsRow {
					row = append(row, b)
				} else {
					// Beyond row/limit, buttons degrade to plain labels.
					sb.WriteString(b.label)
					sb.WriteString(" ")
				}
			}
			if len(row) > 0 {
				rows++
				sb.WriteString(renderMarkupRow(row, align))
			}
			i = j + 1
		}
		sb.WriteString(line[pos:])
		converted = append(converted, sb.String())
	}
	return strings.Join(converted, "\n")
}

// stripButtonMarkup replaces <button> tags with their plain labels, for
// renderers that cannot show interactive buttons (legacy path, rich disabled).
func stripButtonMarkup(text string) string {
	if !strings.Contains(text, "<button") {
		return text
	}
	return markupButtonRe.ReplaceAllStringFunc(text, func(match string) string {
		sub := markupButtonRe.FindStringSubmatch(match)
		return strings.TrimSpace(sub[2])
	})
}

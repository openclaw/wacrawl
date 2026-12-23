package cli

import (
	"fmt"
	"strings"
	"unicode"
)

// escapeLine shows control characters, tabs, and line breaks in a label as
// codes such as \u001b so the label stays on one line.
func escapeLine(value string) string {
	return escapeControls(value, false)
}

// escapeText shows control characters as codes and keeps tabs and line breaks.
func escapeText(value string) string {
	return escapeControls(strings.ReplaceAll(value, "\r\n", "\n"), true)
}

func escapeControls(value string, multiline bool) string {
	var out strings.Builder
	out.Grow(len(value))
	for _, r := range value {
		layout := multiline && (r == '\n' || r == '\t')
		if !layout && (unicode.IsControl(r) || r == '\u2028' || r == '\u2029') {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

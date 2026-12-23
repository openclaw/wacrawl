package cli

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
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
	for i, r := range value {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(value[i:], string(r)):
			fmt.Fprintf(&out, `\x%02x`, value[i])
		case multiline && (r == '\n' || r == '\t'):
			out.WriteRune(r)
		case unicode.IsControl(r) || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

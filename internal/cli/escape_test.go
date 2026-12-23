package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openclaw/wacrawl/internal/store"
)

func TestTextOutputShowsControlCharactersAsCodes(t *testing.T) {
	label := "na\ame\x1b[1m\nx\u009b\u2028 👋🏽"
	labelText := `na\u0007me\u001b[1m\u000ax\u009b\u2028 👋🏽`
	body := "one\ttwo\nthree\r\x7f שלום"
	messages := []store.Message{{ChatName: label, SenderName: label, MessageID: "m1", Text: body}}
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"chats", []store.Chat{{Kind: "group", JID: "g1", Name: label}}, labelText},
		{"messages", messages, labelText + " / " + labelText + " / m1\none\ttwo\nthree\\u000d\\u007f שלום\n"},
		{"sql", sqlQueryResult{columns: []string{"name"}, rows: []map[string]any{{"name": "a\a\nb"}}}, `a\u0007 b`},
		{"formatted JSON", map[string]string{"name": "a\x7f\u009b"}, `"name": "a\u007f\u009b"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := (&app{stdout: &out}).print(tc.value); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("output = %q, want %q", out.String(), tc.want)
			}
		})
	}

	var out bytes.Buffer
	if err := (&app{stdout: &out, json: true}).print(messages); err != nil {
		t.Fatal(err)
	}
	var decoded []store.Message
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].ChatName != label || decoded[0].Text != body {
		t.Fatalf("JSON values changed: %#v", decoded)
	}
}

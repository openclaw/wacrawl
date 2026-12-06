package store

import "testing"

func TestObservableMessageTypeCorrection(t *testing.T) {
	for _, tc := range []struct {
		name     string
		old, new Message
		equal    bool
	}{
		{"contact label", Message{RawType: 4, MessageType: "location"}, Message{RawType: 4, MessageType: "contact"}, true},
		{"location label", Message{RawType: 5, MessageType: "contact"}, Message{RawType: 5, MessageType: "location"}, true},
		{"raw type edit", Message{RawType: 4, MessageType: "location"}, Message{RawType: 5, MessageType: "location"}, false},
		{"payload edit", Message{RawType: 4, MessageType: "location", Text: "before"}, Message{RawType: 4, MessageType: "contact", Text: "after"}, false},
		{"other label", Message{RawType: 4, MessageType: "custom"}, Message{RawType: 4, MessageType: "contact"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldJSON, err := observableMessageJSON(tc.old)
			if err != nil {
				t.Fatal(err)
			}
			newJSON, err := observableMessageJSON(tc.new)
			if err != nil {
				t.Fatal(err)
			}
			if (oldJSON == newJSON) != tc.equal {
				t.Fatalf("comparison equal=%v, want=%v: %s / %s", oldJSON == newJSON, tc.equal, oldJSON, newJSON)
			}
		})
	}
}

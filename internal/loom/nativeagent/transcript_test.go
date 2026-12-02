package nativeagent

import (
	"context"
	"strings"
	"testing"
)

func TestImportClosedConversations(t *testing.T) {
	id := NewID()
	for _, tc := range []struct{ name, input string }{
		{"claude", `{"type":"user","sessionId":"ID","cwd":"/sample","message":{"content":"hi"}}
{"type":"assistant","sessionId":"ID","message":{"content":[{"type":"text","text":"hello"}]}}`},
		{"codex", `{"type":"session_meta","payload":{"id":"ID","cwd":"/sample"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"hi"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			input := strings.ReplaceAll(tc.input, "ID", id)
			r, e := ImportCLITranscript(root, strings.NewReader(input))
			if e != nil || !r.Session.Archive || r.Events != 2 || r.Session.Provider != tc.name {
				t.Fatal(r, e)
			}
			if _, e = ImportCLITranscript(root, strings.NewReader(input+"\ninvalid")); e == nil {
				t.Fatal("partial import")
			}
			again, e := ImportCLITranscript(root, strings.NewReader(input))
			if e != nil || again.Session.ID != r.Session.ID {
				t.Fatal(again, e)
			}
			var texts []string
			e = VisitEvents(context.Background(), root, r.Session.ID, func(e Event) { texts = append(texts, e.Text) })
			if e != nil || strings.Join(texts, "/") != "hi/hello" {
				t.Fatal(texts, e)
			}
		})
	}
}

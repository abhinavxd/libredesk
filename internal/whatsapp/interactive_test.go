package whatsapp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestInteractiveNormalize(t *testing.T) {
	long := func(n int) string { return strings.Repeat("x", n) }
	rows := func(titles ...string) []InteractiveRow {
		out := make([]InteractiveRow, 0, len(titles))
		for _, t := range titles {
			out = append(out, InteractiveRow{ID: "client-id", Title: t, Description: "d"})
		}
		return out
	}
	for name, tc := range map[string]struct {
		in   Interactive
		body string
		want InteractiveProblem
	}{
		"buttons":           {Interactive{Type: "Button", Buttons: rows(" Sí ", "No", "")}, "¿Vienes?", InteractiveOK},
		"no body":           {Interactive{Type: "button", Buttons: rows("Sí")}, "  ", InteractiveBadBody},
		"long body":         {Interactive{Type: "button", Buttons: rows("Sí")}, long(MaxInteractiveBody + 1), InteractiveBadBody},
		"long footer":       {Interactive{Type: "button", Footer: long(61), Buttons: rows("Sí")}, "b", InteractiveBadFooter},
		"no buttons":        {Interactive{Type: "button", Buttons: rows("", " ")}, "b", InteractiveBadButtons},
		"four buttons":      {Interactive{Type: "button", Buttons: rows("a", "b", "c", "d")}, "b", InteractiveBadButtons},
		"long button":       {Interactive{Type: "button", Buttons: rows(long(21))}, "b", InteractiveBadButtons},
		"same buttons":      {Interactive{Type: "button", Buttons: rows("Sí", "sí")}, "b", InteractiveBadButtons},
		"list":              {Interactive{Type: "list", ListButton: "Ver", Rows: rows("Uno", "Dos")}, "b", InteractiveOK},
		"list no button":    {Interactive{Type: "list", Rows: rows("Uno")}, "b", InteractiveBadList},
		"list eleven rows":  {Interactive{Type: "list", ListButton: "Ver", Rows: rows("1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11")}, "b", InteractiveBadList},
		"list long title":   {Interactive{Type: "list", ListButton: "Ver", Rows: rows(long(25))}, "b", InteractiveBadList},
		"list long details": {Interactive{Type: "list", ListButton: "Ver", Rows: []InteractiveRow{{Title: "a", Description: long(73)}}}, "b", InteractiveBadList},
		"unknown type":      {Interactive{Type: "carousel"}, "b", InteractiveBadType},
	} {
		in := tc.in
		if got := in.Normalize(tc.body); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}

	in := Interactive{Type: "button", Buttons: rows(" Sí ", "", "No"), ListButton: "x", Rows: rows("r")}
	if in.Normalize("b") != InteractiveOK {
		t.Fatal("valid buttons refused")
	}
	if len(in.Buttons) != 2 || in.Buttons[0] != (InteractiveRow{ID: "btn_1", Title: "Sí"}) || in.Buttons[1].ID != "btn_2" || in.Rows != nil || in.ListButton != "" {
		t.Fatalf("normalized %+v", in)
	}
}

func TestInteractivePayload(t *testing.T) {
	list := Interactive{Type: "list", Footer: "pie", ListButton: "Ver", Rows: []InteractiveRow{{Title: "Uno", Description: "primero"}, {Title: "Dos"}}}
	list.Normalize("cuerpo")
	got, _ := json.Marshal(list.Payload("cuerpo"))
	want := `{"action":{"button":"Ver","sections":[{"rows":[{"description":"primero","id":"row_1","title":"Uno"},{"id":"row_2","title":"Dos"}]}]},"body":{"text":"cuerpo"},"footer":{"text":"pie"},"type":"list"}`
	if string(got) != want {
		t.Fatalf("list payload\n got %s\nwant %s", got, want)
	}
	buttons := Interactive{Type: "button", Buttons: []InteractiveRow{{Title: "Sí"}}}
	buttons.Normalize("b")
	got, _ = json.Marshal(buttons.Payload("b"))
	want = `{"action":{"buttons":[{"reply":{"id":"btn_1","title":"Sí"},"type":"reply"}]},"body":{"text":"b"},"type":"button"}`
	if string(got) != want {
		t.Fatalf("button payload\n got %s\nwant %s", got, want)
	}
}

func TestSendReactionAndTypingIndicator(t *testing.T) {
	var bodies []map[string]any
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		decode(t, r, &body)
		bodies = append(bodies, body)
		writeJSON(w, 200, map[string]any{"messages": []map[string]string{{"id": "wamid.R"}}, "success": true})
	})
	if _, err := c.SendReaction(context.Background(), testAccount(), "34600000000", "wamid.1", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := c.SendTypingIndicator(context.Background(), testAccount(), "wamid.2"); err != nil {
		t.Fatal(err)
	}
	reaction, _ := bodies[0]["reaction"].(map[string]any)
	if bodies[0]["type"] != "reaction" || bodies[0]["to"] != "34600000000" || reaction["message_id"] != "wamid.1" || reaction["emoji"] != "👍" {
		t.Fatalf("reaction payload %v", bodies[0])
	}
	typing, _ := bodies[1]["typing_indicator"].(map[string]any)
	if bodies[1]["status"] != "read" || bodies[1]["message_id"] != "wamid.2" || typing["type"] != "text" {
		t.Fatalf("typing payload %v", bodies[1])
	}
}

func TestExtractMessages_Reaction(t *testing.T) {
	p, err := ParsePayload([]byte(`{"entry":[{"changes":[{"field":"messages","value":{
		"metadata":{"phone_number_id":"PN-1"},
		"messages":[
			{"from":"34600","id":"wamid.R1","timestamp":"1716000000","type":"reaction","reaction":{"message_id":"wamid.OUT","emoji":"👍"}},
			{"from":"34600","id":"wamid.R2","timestamp":"1716000001","type":"reaction","reaction":{"message_id":"wamid.OUT"}}
		]}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	msgs := p.ExtractMessages()
	if len(msgs) != 2 || msgs[0].ReactionMessageID != "wamid.OUT" || msgs[0].ReactionEmoji != "👍" || msgs[1].ReactionEmoji != "" || msgs[1].ReactionMessageID != "wamid.OUT" {
		t.Fatalf("parsed %+v", msgs)
	}
}

package whatsapp

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Interactive message kinds and Meta's limits on them.
const (
	InteractiveButton = "button"
	InteractiveList   = "list"

	MaxInteractiveBody        = 1024
	MaxInteractiveFooter      = 60
	MaxReplyButtons           = 3
	MaxReplyButtonTitle       = 20
	MaxListButton             = 20
	MaxListRows               = 10
	MaxListRowTitle           = 24
	MaxListRowDescription     = 72
	interactiveIDButtonPrefix = "btn_"
	interactiveIDRowPrefix    = "row_"
)

// Interactive is an outgoing message with reply buttons or a list of options. Its body is the message text.
type Interactive struct {
	Type       string           `json:"type"`
	Footer     string           `json:"footer,omitempty"`
	Buttons    []InteractiveRow `json:"buttons,omitempty"`
	ListButton string           `json:"list_button,omitempty"`
	Rows       []InteractiveRow `json:"rows,omitempty"`
}

// InteractiveRow is a reply button or a list option.
type InteractiveRow struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// InteractiveProblem names what is wrong with an interactive message, or is empty when Meta accepts it.
type InteractiveProblem string

const (
	InteractiveOK         InteractiveProblem = ""
	InteractiveBadType    InteractiveProblem = "type"
	InteractiveBadBody    InteractiveProblem = "body"
	InteractiveBadFooter  InteractiveProblem = "footer"
	InteractiveBadButtons InteractiveProblem = "buttons"
	InteractiveBadList    InteractiveProblem = "list"
)

// Normalize trims the texts, drops empty rows, assigns stable reply ids and reports what Meta would refuse.
func (i *Interactive) Normalize(body string) InteractiveProblem {
	i.Type = strings.ToLower(strings.TrimSpace(i.Type))
	i.Footer = strings.TrimSpace(i.Footer)
	i.ListButton = strings.TrimSpace(i.ListButton)
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > MaxInteractiveBody {
		return InteractiveBadBody
	}
	if utf8.RuneCountInString(i.Footer) > MaxInteractiveFooter {
		return InteractiveBadFooter
	}
	switch i.Type {
	case InteractiveButton:
		i.ListButton, i.Rows = "", nil
		i.Buttons = cleanRows(i.Buttons, interactiveIDButtonPrefix, false)
		if len(i.Buttons) == 0 || len(i.Buttons) > MaxReplyButtons || !rowsFit(i.Buttons, MaxReplyButtonTitle, 0) {
			return InteractiveBadButtons
		}
	case InteractiveList:
		i.Buttons = nil
		i.Rows = cleanRows(i.Rows, interactiveIDRowPrefix, true)
		if i.ListButton == "" || utf8.RuneCountInString(i.ListButton) > MaxListButton ||
			len(i.Rows) == 0 || len(i.Rows) > MaxListRows || !rowsFit(i.Rows, MaxListRowTitle, MaxListRowDescription) {
			return InteractiveBadList
		}
	default:
		return InteractiveBadType
	}
	return InteractiveOK
}

func cleanRows(rows []InteractiveRow, prefix string, keepDescription bool) []InteractiveRow {
	out := make([]InteractiveRow, 0, len(rows))
	for _, r := range rows {
		r.Title = strings.TrimSpace(r.Title)
		r.Description = strings.TrimSpace(r.Description)
		if !keepDescription {
			r.Description = ""
		}
		if r.Title == "" {
			continue
		}
		r.ID = prefix + strconv.Itoa(len(out)+1)
		out = append(out, r)
	}
	return out
}

// rowsFit checks the length limits and that no two titles are the same, which Meta rejects.
func rowsFit(rows []InteractiveRow, maxTitle, maxDescription int) bool {
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		key := strings.ToLower(r.Title)
		if seen[key] || utf8.RuneCountInString(r.Title) > maxTitle || utf8.RuneCountInString(r.Description) > maxDescription {
			return false
		}
		seen[key] = true
	}
	return true
}

// Payload is the "interactive" object of Meta's send API.
func (i Interactive) Payload(body string) map[string]any {
	out := map[string]any{
		"type": i.Type,
		"body": map[string]any{"text": body},
	}
	if i.Footer != "" {
		out["footer"] = map[string]any{"text": i.Footer}
	}
	switch i.Type {
	case InteractiveButton:
		buttons := make([]map[string]any, 0, len(i.Buttons))
		for _, b := range i.Buttons {
			buttons = append(buttons, map[string]any{"type": "reply", "reply": map[string]any{"id": b.ID, "title": b.Title}})
		}
		out["action"] = map[string]any{"buttons": buttons}
	case InteractiveList:
		rows := make([]map[string]any, 0, len(i.Rows))
		for _, r := range i.Rows {
			row := map[string]any{"id": r.ID, "title": r.Title}
			if r.Description != "" {
				row["description"] = r.Description
			}
			rows = append(rows, row)
		}
		out["action"] = map[string]any{"button": i.ListButton, "sections": []map[string]any{{"rows": rows}}}
	}
	return out
}

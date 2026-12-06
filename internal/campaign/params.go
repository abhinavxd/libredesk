package campaign

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/campaign/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
)

// Contact variables a parameter value may hold, as {{first_name}} or, with a fallback for
// contacts without the value, {{first_name|amigo}}. {{attr.<key>}} reads a contact attribute.
var variables = []string{"first_name", "last_name", "full_name", "email", "phone", "country"}

var variableRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.\-]+)\s*(?:\|([^{}]*))?\}\}`)

// maxParamLength is the longest value Meta takes for a template parameter.
const maxParamLength = 1024

// ParamError is a parameter ValidateParams rejects. Kind is required, too_long or
// unknown_variable.
type ParamError struct {
	Kind     string
	Key      string
	Variable string
}

func (e ParamError) Error() string {
	if e.Kind == "unknown_variable" {
		return fmt.Sprintf("unknown variable {{%s}} in %s", e.Variable, e.Key)
	}
	return fmt.Sprintf("%s: %s", e.Key, e.Kind)
}

// Variables lists the contact variables, for the UI.
func Variables() []string {
	return append([]string(nil), variables...)
}

// RequiredParams lists the parameter keys a template needs: body:<n>, header:<n> for a text
// header and button_url_<i> for each URL button with a placeholder.
func RequiredParams(t wtmodels.Template) []string {
	var keys []string
	if t.HeaderType.Valid && strings.EqualFold(t.HeaderType.String, "TEXT") {
		for _, k := range whatsapp.OrderedPlaceholders(t.HeaderContent.String) {
			keys = append(keys, "header:"+k)
		}
	}
	for _, k := range whatsapp.OrderedPlaceholders(t.BodyContent) {
		keys = append(keys, "body:"+k)
	}
	if len(t.Buttons) > 0 {
		var btns []whatsapp.TemplateButton
		if err := json.Unmarshal(t.Buttons, &btns); err == nil {
			for i, b := range btns {
				if strings.EqualFold(b.Type, "URL") && len(whatsapp.OrderedPlaceholders(b.URL)) > 0 {
					keys = append(keys, "button_url_"+strconv.Itoa(i))
				}
			}
		}
	}
	return keys
}

// ValidateParams checks that params fill every parameter of t, keeps only those, and that their
// variables exist.
func ValidateParams(t wtmodels.Template, params models.Params) (models.Params, error) {
	out := models.Params{}
	for _, key := range RequiredParams(t) {
		v := strings.TrimSpace(params[key])
		if v == "" {
			return nil, ParamError{Kind: "required", Key: key}
		}
		if utf8.RuneCountInString(v) > maxParamLength {
			return nil, ParamError{Kind: "too_long", Key: key}
		}
		for _, m := range variableRe.FindAllStringSubmatch(v, -1) {
			if !knownVariable(m[1]) {
				return nil, ParamError{Kind: "unknown_variable", Key: key, Variable: m[1]}
			}
		}
		out[key] = v
	}
	return out, nil
}

func knownVariable(name string) bool {
	if key, ok := strings.CutPrefix(name, "attr."); ok {
		return key != ""
	}
	for _, v := range variables {
		if v == name {
			return true
		}
	}
	return false
}

// MissingValueError names the parameter left empty for a contact.
type MissingValueError struct{ Key string }

func (e MissingValueError) Error() string { return "no value for " + e.Key }

// RenderParams fills the variables of params for one contact. A parameter that ends up empty
// is an error, because Meta rejects empty parameters.
func RenderParams(params models.Params, c models.Contact) (map[string]string, error) {
	var attrs map[string]any
	if len(c.CustomAttributesRaw) > 0 {
		_ = json.Unmarshal(c.CustomAttributesRaw, &attrs)
	}
	out := make(map[string]string, len(params))
	for key, tmpl := range params {
		v := variableRe.ReplaceAllStringFunc(tmpl, func(match string) string {
			m := variableRe.FindStringSubmatch(match)
			val := variableValue(m[1], c, attrs)
			if strings.TrimSpace(val) == "" {
				return strings.TrimSpace(m[2])
			}
			return val
		})
		v = cleanParam(v)
		if v == "" {
			return nil, MissingValueError{Key: key}
		}
		out[key] = v
	}
	return out, nil
}

func variableValue(name string, c models.Contact, attrs map[string]any) string {
	first := c.FirstName
	// Contacts created from an incoming message or an import without a name get their number
	// as first name; a greeting reads better with the fallback.
	if looksLikePhone(first) {
		first = ""
	}
	switch name {
	case "first_name":
		return first
	case "last_name":
		return c.LastName
	case "full_name":
		return strings.TrimSpace(first + " " + c.LastName)
	case "email":
		return c.Email
	case "phone":
		if c.WAID == "" {
			return ""
		}
		return "+" + c.WAID
	case "country":
		return c.Country
	}
	if key, ok := strings.CutPrefix(name, "attr."); ok {
		switch v := attrs[key].(type) {
		case nil:
			return ""
		case string:
			return v
		case bool:
			if v {
				return "true"
			}
			return "false"
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		default:
			b, _ := json.Marshal(v)
			return string(b)
		}
	}
	return ""
}

var spacesRe = regexp.MustCompile(` {4,}`)

// cleanParam makes a value acceptable to Meta, which rejects parameters with line breaks, tabs
// or more than four spaces in a row.
func cleanParam(v string) string {
	v = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(v)
	v = spacesRe.ReplaceAllString(v, "   ")
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > maxParamLength {
		v = string([]rune(v)[:maxParamLength])
	}
	return v
}

// looksLikePhone tells whether a name is only a phone number.
func looksLikePhone(s string) bool {
	digits := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '+' || r == ' ' || r == '-' || r == '(' || r == ')':
		default:
			return false
		}
	}
	return digits >= 6
}

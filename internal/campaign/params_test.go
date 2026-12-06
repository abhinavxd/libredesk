package campaign

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/abhinavxd/libredesk/internal/campaign/models"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/volatiletech/null/v9"
)

func testTemplate() wtmodels.Template {
	return wtmodels.Template{
		HeaderType:    null.StringFrom("TEXT"),
		HeaderContent: null.StringFrom("Oferta para {{1}}"),
		BodyContent:   "Hola {{1}}, tu código es {{2}}.",
		Buttons:       json.RawMessage(`[{"type":"URL","text":"Ver","url":"https://x.es/{{1}}"},{"type":"QUICK_REPLY","text":"No"}]`),
	}
}

func TestRequiredParams(t *testing.T) {
	got := RequiredParams(testTemplate())
	want := []string{"header:1", "body:1", "body:2", "button_url_0"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := RequiredParams(wtmodels.Template{BodyContent: "Sin variables"}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestValidateParams(t *testing.T) {
	tm := testTemplate()
	ok := models.Params{"header:1": "{{first_name}}", "body:1": "{{first_name|cliente}}", "body:2": "{{attr.code}}", "button_url_0": "{{attr.code}}", "body:9": "extra"}
	out, err := ValidateParams(tm, ok)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := out["body:9"]; kept || len(out) != 4 {
		t.Errorf("out = %v", out)
	}
	for _, bad := range []models.Params{
		{"header:1": "x", "body:1": "x", "body:2": "  ", "button_url_0": "x"},
		{"header:1": "x", "body:1": "x", "button_url_0": "x"},
		{"header:1": "x", "body:1": "{{nombre}}", "body:2": "x", "button_url_0": "x"},
		{"header:1": "x", "body:1": "{{attr.}}", "body:2": "x", "button_url_0": "x"},
	} {
		var pe ParamError
		if _, err := ValidateParams(tm, bad); !errors.As(err, &pe) {
			t.Errorf("%v: err = %v", bad, err)
		}
	}
}

func TestRenderParams(t *testing.T) {
	c := models.Contact{FirstName: "Ana", LastName: "Ruiz", WAID: "34600112233", Country: "ES",
		CustomAttributesRaw: json.RawMessage(`{"code":"A-1","points":12.5,"vip":true}`)}
	got, err := RenderParams(models.Params{
		"body:1": "{{ full_name }} ({{phone}})",
		"body:2": "{{attr.code}} / {{attr.points}} / {{attr.vip}}",
		"body:3": "{{email|sin email}}",
		"body:4": "línea\n\tdos     tres",
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"body:1": "Ana Ruiz (+34600112233)", "body:2": "A-1 / 12.5 / true", "body:3": "sin email", "body:4": "línea  dos   tres"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}

	// A first name that is the contact's number counts as missing.
	got, err = RenderParams(models.Params{"body:1": "Hola {{first_name|cliente}}", "body:2": "{{full_name|cliente}}"},
		models.Contact{FirstName: "+34 600 112 233", LastName: "Ruiz"})
	if err != nil || got["body:1"] != "Hola cliente" || got["body:2"] != "Ruiz" {
		t.Errorf("got %v, err %v", got, err)
	}
	if got, _ := RenderParams(models.Params{"body:1": "{{first_name}}"}, models.Contact{FirstName: "Room 101"}); got["body:1"] != "Room 101" {
		t.Errorf("name with digits = %q", got["body:1"])
	}

	_, err = RenderParams(models.Params{"body:1": "{{last_name}}"}, models.Contact{FirstName: "Sin apellido"})
	var missing MissingValueError
	if !errors.As(err, &missing) || missing.Key != "body:1" {
		t.Errorf("err = %v", err)
	}
}

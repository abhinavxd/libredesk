package portalform

import (
	"slices"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/portalform/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

func TestGetForCustomerEnforcesAttributePermission(t *testing.T) {
	db := testutil.NewDB(t, "portal_form_permission")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO custom_attribute_definitions (name, description, applies_to, key, data_type, customer_writable) VALUES
		('Protected', 'Team managed', 'conversation', 'protected', 'text', false),
		('Contact field', 'Customer managed', 'contact', 'protected', 'text', true),
		('Allowed', 'Customer managed', 'conversation', 'allowed', 'text', true)`)
	form, err := m.Create(models.Form{Name: "Support", Fields: []models.Field{
		{Key: "message", Label: "Message field", Type: models.FieldTypeText, Target: models.TargetMessage},
		{Key: "protected", Label: "Protected", Type: models.FieldTypeText, Target: models.TargetAttribute, AttributeKey: "protected", Required: true},
		{Key: "allowed", Label: "Allowed", Type: models.FieldTypeText, Target: models.TargetAttribute, AttributeKey: "allowed"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	customer, err := m.GetForCustomer(form.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(customer.Fields) != 2 || customer.Fields[0].Key != "message" || customer.Fields[1].Key != "allowed" {
		t.Fatalf("customer form exposes protected attributes or changes field order: %+v", customer.Fields)
	}
	db.MustExec(`UPDATE custom_attribute_definitions SET customer_writable = false WHERE key = 'allowed'`)
	customer, err = m.GetForCustomer(form.ID)
	if err != nil || len(customer.Fields) != 1 || customer.Fields[0].Key != "message" {
		t.Fatalf("revoked attribute remains in customer form: %+v, %v", customer.Fields, err)
	}
	admin, err := m.Get(form.ID)
	if err != nil || len(admin.Fields) != 3 {
		t.Fatalf("customer permission changed the saved admin form: %+v, %v", admin.Fields, err)
	}
}

func TestGetForCustomerUsesCurrentListChoices(t *testing.T) {
	db := testutil.NewDB(t, "portal_form_choices")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO custom_attribute_definitions (name, description, applies_to, key, data_type, values, customer_writable) VALUES
		('Plan', 'Customer plan', 'conversation', 'plan', 'list', '{Free,Pro}', true)`)
	form, err := m.Create(models.Form{Name: "Support", Fields: []models.Field{
		{Key: "plan", Label: "Plan", Type: models.FieldTypeSelect, Target: models.TargetAttribute, AttributeKey: "plan", Options: []string{"Free", "Pro"}},
		{Key: "area", Label: "Area", Type: models.FieldTypeSelect, Target: models.TargetMessage, Options: []string{"Billing"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(`UPDATE custom_attribute_definitions SET values = '{Pro," Enterprise "," "}' WHERE key = 'plan'`)
	customer, err := m.GetForCustomer(form.ID)
	if err != nil || len(customer.Fields) != 2 {
		t.Fatalf("customer form = %+v, %v", customer.Fields, err)
	}
	if !slices.Equal(customer.Fields[0].Options, []string{"Pro", "Enterprise"}) || !slices.Equal(customer.Fields[1].Options, []string{"Billing"}) {
		t.Fatalf("customer form offers stale choices: %+v", customer.Fields)
	}
}

func TestValidate(t *testing.T) {
	m := &Manager{}
	m.SetI18n(testutil.NewI18n(t))

	field := func(mut func(*models.Field)) models.Field {
		f := models.Field{Key: "client_id", Label: "Client ID", Type: models.FieldTypeText, Target: models.TargetMessage}
		mut(&f)
		return f
	}

	cases := []struct {
		name    string
		form    models.Form
		wantErr bool
	}{
		{"no name", models.Form{}, true},
		{"empty field list", models.Form{Name: "Form"}, false},
		{"CJK label", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Label = strings.Repeat("日", 140) })}}, false},
		{"message field", models.Form{Name: "Form", Fields: []models.Field{field(func(*models.Field) {})}}, false},
		{"bad key", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Key = "Client ID" })}}, true},
		{"duplicate key", models.Form{Name: "Form", Fields: []models.Field{field(func(*models.Field) {}), field(func(*models.Field) {})}}, true},
		{"no label", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Label = " " })}}, true},
		{"unknown type", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Type = "range" })}}, true},
		{"select without options", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Type = models.FieldTypeSelect })}}, true},
		{"select with options", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) {
			f.Type = models.FieldTypeSelect
			f.Options = []string{"a"}
		})}}, false},
		{"attribute without key", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Target = models.TargetAttribute })}}, true},
		{"unknown target", models.Form{Name: "Form", Fields: []models.Field{field(func(f *models.Field) { f.Target = "email" })}}, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			encoded, err := m.validate(c.form)
			if !c.wantErr && c.form.Fields == nil && string(encoded) != "[]" {
				t.Fatalf("empty fields stored as %s", encoded)
			}
			if (err != nil) != c.wantErr {
				t.Fatalf("wantErr %v, got %v", c.wantErr, err)
			}
		})
	}
}

func TestValidateClearsAttributeKeyOnMessageField(t *testing.T) {
	m := &Manager{}
	m.SetI18n(testutil.NewI18n(t))
	form := models.Form{Name: "Form", Fields: []models.Field{
		{Key: "client_id", Label: "Client ID", Type: models.FieldTypeText, Target: models.TargetMessage, AttributeKey: "stale"},
	}}
	if _, err := m.validate(form); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if form.Fields[0].AttributeKey != "" {
		t.Fatalf("attribute key not cleared: %q", form.Fields[0].AttributeKey)
	}
}

func TestValidateFieldCap(t *testing.T) {
	m := &Manager{}
	m.SetI18n(testutil.NewI18n(t))
	fields := make([]models.Field, maxFields+1)
	for i := range fields {
		fields[i] = models.Field{Key: "f" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Label: "L", Type: models.FieldTypeText, Target: models.TargetMessage}
	}
	if _, err := m.validate(models.Form{Name: "Form", Fields: fields}); err == nil {
		t.Fatal("want error over the field cap")
	}
}

func TestValidationUsesUpdatedLanguage(t *testing.T) {
	m := &Manager{}
	m.SetI18n(testutil.NewI18n(t))
	_, before := m.validate(models.Form{})
	next, err := i18n.New([]byte(`{"_.code":"test","_.name":"Test","globals.messages.required":"A translated error"}`))
	if err != nil {
		t.Fatal(err)
	}
	m.SetI18n(next)
	_, after := m.validate(models.Form{})
	if before == nil || after == nil || after.Error() != "A translated error" || before.Error() == after.Error() {
		t.Fatalf("language update: before=%v after=%v", before, after)
	}
}

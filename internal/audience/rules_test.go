package audience

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/audience/models"
)

func cond(field, op, key, value string) models.Condition {
	return models.Condition{Field: field, Op: op, Key: key, Value: models.FlexString(value)}
}

func TestNormalizeRules(t *testing.T) {
	ok := []models.Condition{
		cond("tag", "has", "", "3"),
		cond(" Channel ", "NOT_HAS", "", "whatsapp"),
		cond("consent", "is", "", "granted"),
		cond("country", "is_not", "", "ES"),
		cond("attribute", "equals", "plan", "pro"),
		cond("attribute", "exists", "plan", ""),
		cond("created", "within_days", "", "30"),
		cond("last_conversation", "older_than_days", "", "90"),
	}
	r, err := NormalizeRules(models.Rules{Conditions: ok})
	if err != nil {
		t.Fatal(err)
	}
	if r.Match != "all" || r.Conditions[1].Field != "channel" || r.Conditions[1].Op != "not_has" {
		t.Errorf("not normalized: %+v", r)
	}

	bad := []models.Condition{
		cond("tag", "has", "", "vip"),
		cond("tag", "is", "", "3"),
		cond("channel", "has", "", "fax"),
		cond("consent", "is", "", "maybe"),
		cond("country", "is", "", ""),
		cond("attribute", "equals", "bad key!", "x"),
		cond("attribute", "equals", "plan", ""),
		cond("attribute", "matches", "plan", "x"),
		cond("created", "within_days", "", "0"),
		cond("created", "within_days", "", "abc"),
		cond("last_conversation", "before", "", "5"),
		cond("password", "is", "", "x"),
	}
	for _, c := range bad {
		if _, err := NormalizeRules(models.Rules{Conditions: []models.Condition{c}}); !errors.Is(err, ErrInvalidRules) {
			t.Errorf("%+v: err = %v, want invalid", c, err)
		}
	}
	if _, err := NormalizeRules(models.Rules{Match: "some"}); err == nil {
		t.Error("match some accepted")
	}
	many := make([]models.Condition, maxConditions+1)
	for i := range many {
		many[i] = cond("consent", "is", "", "granted")
	}
	if _, err := NormalizeRules(models.Rules{Conditions: many}); err == nil {
		t.Error("too many conditions accepted")
	}
}

func TestWhereSQLKeepsValuesInArguments(t *testing.T) {
	r, err := NormalizeRules(models.Rules{Match: "any", Conditions: []models.Condition{
		cond("country", "is", "", "ES'; DROP TABLE users; --"),
		cond("attribute", "contains", "plan", "50%_off"),
		cond("tag", "not_has", "", "7"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	var b sqlBuilder
	b.arg("first")
	sql := b.whereSQL(r)
	if strings.Contains(sql, "DROP") || strings.Contains(sql, "50%") {
		t.Errorf("value in SQL: %s", sql)
	}
	if !strings.Contains(sql, " OR ") || !strings.Contains(sql, "$2") || strings.Contains(sql, "$1)") {
		t.Errorf("unexpected SQL: %s", sql)
	}
	if len(b.args) != 5 || b.args[3] != `%50\%\_off%` {
		t.Errorf("args = %#v", b.args)
	}
}

func TestFlexStringAcceptsNumbers(t *testing.T) {
	var c models.Condition
	if err := json.Unmarshal([]byte(`{"field":"created","op":"within_days","value":30}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Value != "30" {
		t.Errorf("value = %q", c.Value)
	}
	if err := json.Unmarshal([]byte(`{"value":{"a":1}}`), &c); err == nil {
		t.Error("object accepted as value")
	}
}

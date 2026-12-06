package audience

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/abhinavxd/libredesk/internal/audience/models"
)

const (
	maxConditions = 20
	maxValueLen   = 500
	maxDays       = 3650
)

// Channels a segment can require. "email" and "phone" read the contact's own fields; the
// others need an identity in that channel.
var segmentChannels = map[string]bool{
	"email": true, "phone": true, "whatsapp": true, "telegram": true,
	"messenger": true, "instagram": true, "api": true, "livechat": true,
}

var attributeKeyRe = regexp.MustCompile(`^[a-zA-Z0-9_\-]{1,100}$`)

// ErrInvalidRules is wrapped by every rule validation error.
var ErrInvalidRules = errors.New("invalid segment rules")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidRules, fmt.Sprintf(format, a...))
}

// NormalizeRules validates rules and fills defaults.
func NormalizeRules(r models.Rules) (models.Rules, error) {
	r.Match = strings.ToLower(strings.TrimSpace(r.Match))
	if r.Match == "" {
		r.Match = "all"
	}
	if r.Match != "all" && r.Match != "any" {
		return r, invalid("match must be all or any")
	}
	if len(r.Conditions) > maxConditions {
		return r, invalid("at most %d conditions", maxConditions)
	}
	if r.Conditions == nil {
		r.Conditions = []models.Condition{}
	}
	for i, c := range r.Conditions {
		c.Field = strings.ToLower(strings.TrimSpace(c.Field))
		c.Op = strings.ToLower(strings.TrimSpace(c.Op))
		c.Key = strings.TrimSpace(c.Key)
		c.Value = models.FlexString(strings.TrimSpace(string(c.Value)))
		if len(c.Value) > maxValueLen {
			return r, invalid("condition %d: value too long", i+1)
		}
		if err := validateCondition(c); err != nil {
			return r, invalid("condition %d: %v", i+1, err)
		}
		r.Conditions[i] = c
	}
	return r, nil
}

func validateCondition(c models.Condition) error {
	v := string(c.Value)
	switch c.Field {
	case "tag":
		if c.Op != "has" && c.Op != "not_has" {
			return errors.New("tag op must be has or not_has")
		}
		if n, err := strconv.Atoi(v); err != nil || n <= 0 {
			return errors.New("tag value must be a tag id")
		}
	case "channel":
		if c.Op != "has" && c.Op != "not_has" {
			return errors.New("channel op must be has or not_has")
		}
		if !segmentChannels[v] {
			return fmt.Errorf("unknown channel %q", v)
		}
	case "consent":
		if c.Op != "is" && c.Op != "is_not" {
			return errors.New("consent op must be is or is_not")
		}
		if !models.ValidConsent(v) {
			return fmt.Errorf("unknown consent %q", v)
		}
	case "country":
		if c.Op != "is" && c.Op != "is_not" {
			return errors.New("country op must be is or is_not")
		}
		if v == "" {
			return errors.New("country needs a value")
		}
	case "attribute":
		if !attributeKeyRe.MatchString(c.Key) {
			return errors.New("attribute needs a valid key")
		}
		switch c.Op {
		case "exists", "not_exists":
		case "equals", "not_equals", "contains":
			if v == "" {
				return errors.New("attribute needs a value")
			}
		default:
			return errors.New("attribute op must be equals, not_equals, contains, exists or not_exists")
		}
	case "created", "last_conversation":
		if c.Op != "within_days" && c.Op != "older_than_days" {
			return errors.New("op must be within_days or older_than_days")
		}
		if n, err := strconv.Atoi(v); err != nil || n < 1 || n > maxDays {
			return fmt.Errorf("days must be between 1 and %d", maxDays)
		}
	default:
		return fmt.Errorf("unknown field %q", c.Field)
	}
	return nil
}

// sqlBuilder collects positional arguments for a query.
type sqlBuilder struct {
	args []any
}

func (b *sqlBuilder) arg(v any) string {
	b.args = append(b.args, v)
	return "$" + strconv.Itoa(len(b.args))
}

// whereSQL returns the condition that selects the segment's contacts from "users u", with
// its arguments numbered after the ones already in b. Rules must be normalized. Blocked and
// deleted contacts and visitors are never members.
func (b *sqlBuilder) whereSQL(r models.Rules) string {
	base := "u.type = 'contact' AND u.deleted_at IS NULL AND u.enabled"
	if len(r.Conditions) == 0 {
		return base
	}
	parts := make([]string, 0, len(r.Conditions))
	for _, c := range r.Conditions {
		parts = append(parts, b.conditionSQL(c))
	}
	join := " AND "
	if r.Match == "any" {
		join = " OR "
	}
	return base + " AND (" + strings.Join(parts, join) + ")"
}

func (b *sqlBuilder) conditionSQL(c models.Condition) string {
	v := string(c.Value)
	not := func(negate bool, s string) string {
		if negate {
			return "NOT " + s
		}
		return s
	}
	switch c.Field {
	case "tag":
		id, _ := strconv.Atoi(v)
		return not(c.Op == "not_has", "EXISTS (SELECT 1 FROM contact_tags ct WHERE ct.contact_id = u.id AND ct.tag_id = "+b.arg(id)+")")
	case "channel":
		var s string
		switch v {
		case "email":
			s = "(COALESCE(u.email, '') <> '')"
		case "phone":
			s = "(COALESCE(u.phone_number, '') <> '')"
		default:
			s = "EXISTS (SELECT 1 FROM contact_channel_identities ci WHERE ci.contact_id = u.id AND ci.channel = " + b.arg(v) + "::channels)"
		}
		return not(c.Op == "not_has", s)
	case "consent":
		return not(c.Op == "is_not", "(u.marketing_consent = "+b.arg(v)+"::marketing_consent)")
	case "country":
		return not(c.Op == "is_not", "(lower(COALESCE(u.country, '')) = lower("+b.arg(v)+"))")
	case "attribute":
		key := b.arg(c.Key)
		switch c.Op {
		case "exists":
			return "(u.custom_attributes ? " + key + ")"
		case "not_exists":
			return "NOT (u.custom_attributes ? " + key + ")"
		case "equals":
			return "(lower(u.custom_attributes->>" + key + ") = lower(" + b.arg(v) + "))"
		case "not_equals":
			return "(lower(COALESCE(u.custom_attributes->>" + key + ", '')) <> lower(" + b.arg(v) + "))"
		default: // contains
			return "(u.custom_attributes->>" + key + " ILIKE " + b.arg("%"+escapeLike(v)+"%") + " ESCAPE '\\')"
		}
	case "created":
		days, _ := strconv.Atoi(v)
		cmp := ">="
		if c.Op == "older_than_days" {
			cmp = "<"
		}
		return "(u.created_at " + cmp + " now() - make_interval(days => " + b.arg(days) + "))"
	default: // last_conversation
		days, _ := strconv.Atoi(v)
		s := "EXISTS (SELECT 1 FROM conversations cv WHERE cv.contact_id = u.id AND cv.last_message_at >= now() - make_interval(days => " + b.arg(days) + "))"
		return not(c.Op == "older_than_days", s)
	}
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// FilterSQL returns the condition that selects the contacts of rules from "users u", with its
// arguments numbered after args, and args with those arguments appended. Other packages use it
// to build queries over a segment.
func FilterSQL(rules models.Rules, args []any) (string, []any, error) {
	rules, err := NormalizeRules(rules)
	if err != nil {
		return "", nil, err
	}
	b := sqlBuilder{args: append([]any(nil), args...)}
	where := b.whereSQL(rules)
	return where, b.args, nil
}

package audience

import (
	"errors"
	"fmt"
	"strings"

	"github.com/abhinavxd/libredesk/internal/audience/models"
	"github.com/abhinavxd/libredesk/internal/countries"
	"github.com/abhinavxd/libredesk/internal/stringutil"
)

// Import columns. Custom attributes use "attr.<key>" columns.
const (
	ColFirstName    = "first_name"
	ColLastName     = "last_name"
	ColEmail        = "email"
	ColPhone        = "phone"
	ColPhoneCountry = "phone_country"
	ColCountry      = "country"
	ColTags         = "tags"
	ColConsent      = "marketing_consent"
	attrPrefix      = "attr."
	// MaxImportRows bounds one CSV file.
	MaxImportRows = 50000
)

// ImportColumns maps the CSV header to column positions.
type ImportColumns struct {
	index map[string]int
	// Attributes maps attribute keys to their column.
	Attributes map[string]int
}

// ParseImportHeader reads the header row. It needs an email or a phone column.
func ParseImportHeader(header []string) (ImportColumns, error) {
	cols := ImportColumns{index: map[string]int{}, Attributes: map[string]int{}}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if h == "" {
			continue
		}
		if strings.HasPrefix(h, attrPrefix) {
			key := strings.TrimSpace(h[len(attrPrefix):])
			if !attributeKeyRe.MatchString(key) {
				return cols, fmt.Errorf("invalid attribute column %q", h)
			}
			cols.Attributes[key] = i
			continue
		}
		if _, dup := cols.index[h]; dup {
			return cols, fmt.Errorf("duplicate column %q", h)
		}
		cols.index[h] = i
	}
	_, hasEmail := cols.index[ColEmail]
	_, hasPhone := cols.index[ColPhone]
	if !hasEmail && !hasPhone {
		return cols, errors.New("the file needs an email or a phone column")
	}
	return cols, nil
}

func (c ImportColumns) get(record []string, col string) string {
	i, ok := c.index[col]
	if !ok || i >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[i])
}

// ImportRow is one contact read from the CSV.
type ImportRow struct {
	FirstName string
	LastName  string
	Email     string
	// PhoneLocal is the number without the dial code, PhoneCountry its ISO country code and
	// WAID the full number as WhatsApp identifies it (dial code and number, digits only).
	PhoneLocal   string
	PhoneCountry string
	WAID         string
	Country      string
	Tags         []string
	// Consent is "", granted or revoked.
	Consent    string
	Attributes map[string]string
}

// ParseImportRow reads one record. defaultCountry (ISO code) reads phones written without
// their dial code; a phone_country column overrides it per row.
func ParseImportRow(cols ImportColumns, record []string, defaultCountry string) (ImportRow, error) {
	row := ImportRow{
		FirstName:  stringutil.TruncateRunes(cols.get(record, ColFirstName), 140),
		LastName:   stringutil.TruncateRunes(cols.get(record, ColLastName), 140),
		Email:      strings.ToLower(cols.get(record, ColEmail)),
		Country:    strings.ToUpper(cols.get(record, ColCountry)),
		Attributes: map[string]string{},
	}
	if row.Email != "" && !stringutil.ValidEmail(row.Email) {
		return row, fmt.Errorf("invalid email %q", row.Email)
	}
	if phone := cols.get(record, ColPhone); phone != "" {
		iso := strings.ToUpper(cols.get(record, ColPhoneCountry))
		if iso == "" {
			iso = strings.ToUpper(defaultCountry)
		}
		local, waID, iso, err := parsePhone(phone, iso)
		if err != nil {
			return row, err
		}
		row.PhoneLocal, row.PhoneCountry, row.WAID = local, iso, waID
	}
	// The contact form stores ISO codes, so the column must hold one; without it the phone's
	// country stands in, which lets country segments work for imported lists.
	if row.Country != "" && countries.DialCodeForISO(row.Country) == "" {
		return row, fmt.Errorf("invalid country %q: use a two-letter ISO code", row.Country)
	}
	if row.Country == "" {
		row.Country = row.PhoneCountry
	}
	if row.Email == "" && row.WAID == "" {
		return row, errors.New("the row has no email and no phone")
	}
	for _, t := range strings.FieldsFunc(cols.get(record, ColTags), func(r rune) bool { return r == ';' || r == '|' }) {
		if t = strings.TrimSpace(t); t != "" && len(t) <= 140 {
			row.Tags = append(row.Tags, t)
		}
	}
	consent, err := parseConsent(cols.get(record, ColConsent))
	if err != nil {
		return row, err
	}
	row.Consent = consent
	for key, i := range cols.Attributes {
		if i < len(record) {
			if v := strings.TrimSpace(record[i]); v != "" {
				row.Attributes[key] = stringutil.TruncateRunes(v, 1000)
			}
		}
	}
	return row, nil
}

// parsePhone accepts "+34 600 11 22 33", "0034600112233" or, with a country, "600112233".
func parsePhone(phone, iso string) (local, waID, country string, err error) {
	trimmed := strings.TrimSpace(phone)
	international := strings.HasPrefix(trimmed, "+") || strings.HasPrefix(stringutil.NormalizeWhatsAppPhone(trimmed), "00")
	if iso == "" {
		if !international {
			return "", "", "", fmt.Errorf("phone %q has no country: write it with + and the dial code, or choose a default country", phone)
		}
		iso = isoForInternational(trimmed)
		if iso == "" {
			return "", "", "", fmt.Errorf("unknown dial code in phone %q", phone)
		}
	}
	dial := countries.DialCodeForISO(iso)
	if dial == "" {
		return "", "", "", fmt.Errorf("unknown country %q", iso)
	}
	digits, ok := stringutil.WhatsAppPhoneForDialCode(trimmed, dial)
	if !ok {
		// An international number from another country than the default one.
		if international {
			if other := isoForInternational(trimmed); other != "" && other != iso {
				return parsePhone(phone, other)
			}
		}
		return "", "", "", fmt.Errorf("phone %q does not match country %s", phone, iso)
	}
	local = strings.TrimPrefix(digits, dial)
	if local == "" || len(digits) < 8 || len(digits) > 15 {
		return "", "", "", fmt.Errorf("invalid phone %q", phone)
	}
	return local, digits, iso, nil
}

// isoForInternational returns a country whose dial code starts the number. Shared dial codes
// (+1, +7) return the first country that has it; the wa_id is the same for all of them.
func isoForInternational(phone string) string {
	digits := strings.TrimPrefix(stringutil.NormalizeWhatsAppPhone(phone), "00")
	for n := 4; n >= 1; n-- {
		if len(digits) <= n {
			continue
		}
		if iso := countries.ISOForDialCode(digits[:n]); iso != "" {
			return iso
		}
	}
	return ""
}

func parseConsent(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return "", nil
	case "yes", "y", "si", "sí", "s", "true", "1", "granted", "opt_in", "opt-in":
		return models.ConsentGranted, nil
	case "no", "n", "false", "0", "revoked", "opt_out", "opt-out":
		return models.ConsentRevoked, nil
	}
	return "", fmt.Errorf("invalid marketing_consent %q: use yes or no", s)
}

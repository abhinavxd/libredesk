package audience

import (
	"strings"
	"testing"
)

func TestParseImportHeader(t *testing.T) {
	cols, err := ParseImportHeader([]string{"\ufeffFirst_Name", "Phone", "attr.plan", "Tags"})
	if err != nil {
		t.Fatal(err)
	}
	if cols.index[ColFirstName] != 0 || cols.Attributes["plan"] != 2 {
		t.Errorf("cols = %+v", cols)
	}
	for _, h := range [][]string{{"first_name", "last_name"}, {"email", "email"}, {"email", "attr.bad key"}} {
		if _, err := ParseImportHeader(h); err == nil {
			t.Errorf("header %q accepted", h)
		}
	}
}

func TestParseImportRow(t *testing.T) {
	cols, err := ParseImportHeader(strings.Split("first_name,last_name,email,phone,phone_country,tags,marketing_consent,attr.plan", ","))
	if err != nil {
		t.Fatal(err)
	}
	row, err := ParseImportRow(cols, []string{"Ana", "Pérez", "ANA@example.com", "600 11 22 33", "", "vip; madrid|  ", "sí", "pro"}, "es")
	if err != nil {
		t.Fatal(err)
	}
	if row.Email != "ana@example.com" || row.WAID != "34600112233" || row.PhoneLocal != "600112233" || row.PhoneCountry != "ES" {
		t.Errorf("row = %+v", row)
	}
	if len(row.Tags) != 2 || row.Tags[1] != "madrid" || row.Consent != "granted" || row.Attributes["plan"] != "pro" {
		t.Errorf("row = %+v", row)
	}

	// An international number ignores the default country.
	row, err = ParseImportRow(cols, []string{"Joe", "", "", "+1 (415) 555-0100", "", "", "no", ""}, "ES")
	if err != nil || row.WAID != "14155550100" || row.PhoneCountry != "US" || row.Consent != "revoked" {
		t.Errorf("row = %+v, err = %v", row, err)
	}
	// 00 prefix without a default country.
	row, err = ParseImportRow(cols, []string{"", "", "", "0034 600112233", "", "", "", ""}, "")
	if err != nil || row.WAID != "34600112233" {
		t.Errorf("row = %+v, err = %v", row, err)
	}
	// phone_country column wins over the default.
	row, err = ParseImportRow(cols, []string{"", "", "", "5512345678", "mx", "", "", ""}, "ES")
	if err != nil || row.WAID != "525512345678" || row.PhoneCountry != "MX" {
		t.Errorf("row = %+v, err = %v", row, err)
	}

	if row.Country != "MX" {
		t.Errorf("country = %q, want the phone's", row.Country)
	}

	// An explicit country column is an ISO code and wins over the phone's.
	ccols, err := ParseImportHeader([]string{"email", "phone", "country"})
	if err != nil {
		t.Fatal(err)
	}
	row, err = ParseImportRow(ccols, []string{"a@b.co", "+34600112233", "pt"}, "")
	if err != nil || row.Country != "PT" || row.PhoneCountry != "ES" {
		t.Errorf("row = %+v, err = %v", row, err)
	}
	row, err = ParseImportRow(ccols, []string{"a@b.co", "", ""}, "ES")
	if err != nil || row.Country != "" {
		t.Errorf("email-only row got country %q, err = %v", row.Country, err)
	}
	if _, err := ParseImportRow(ccols, []string{"a@b.co", "", "Spain"}, ""); err == nil {
		t.Error("country name accepted instead of ISO code")
	}

	bad := [][]string{
		{"Ana", "", "", "", "", "", "", ""},             // no email, no phone
		{"Ana", "", "not-an-email", "", "", "", "", ""}, // bad email
		{"Ana", "", "", "600112233", "", "", "", ""},    // national number, no country
		{"Ana", "", "", "+34 12", "", "", "", ""},       // too short
		{"Ana", "", "a@b.co", "", "", "", "maybe", ""},  // bad consent
		{"Ana", "", "", "600112233", "XX", "", "", ""},  // unknown country
	}
	for _, rec := range bad {
		if _, err := ParseImportRow(cols, rec, ""); err == nil {
			t.Errorf("record %q accepted", rec)
		}
	}
}

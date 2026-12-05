package countries

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed countries.json
var countriesJSON []byte

var dialDigitsReplacer = strings.NewReplacer("+", "", "-", "")

var dialCodeByISO = buildDialCodes()

var isoByDialCode = buildISOByDialCode()

// preferredISO picks the country for dial codes several countries share.
var preferredISO = map[string]string{
	"1": "US", "7": "RU", "44": "GB", "47": "NO", "61": "AU", "39": "IT",
	"212": "MA", "262": "RE", "290": "SH", "358": "FI", "590": "GP", "599": "CW",
}

// DialCodeForISO returns the dialing-code digits for an ISO-2 country, "" when unknown.
func DialCodeForISO(iso string) string {
	return dialCodeByISO[iso]
}

func buildDialCodes() map[string]string {
	var list []struct {
		CallingCode string `json:"calling_code"`
		ISO2        string `json:"iso_2"`
	}
	if err := json.Unmarshal(countriesJSON, &list); err != nil {
		panic("countries: invalid countries.json: " + err.Error())
	}

	dialByISO := map[string]string{}
	for _, c := range list {
		prefix := dialDigitsReplacer.Replace(c.CallingCode)
		if prefix == "" || c.ISO2 == "" {
			continue
		}
		if existing, ok := dialByISO[c.ISO2]; !ok || len(prefix) < len(existing) {
			dialByISO[c.ISO2] = prefix
		}
	}
	return dialByISO
}

// ISOForDialCode returns the ISO-2 country of a dial code ("34" is ES), "" when unknown. A code
// several countries share returns the main one ("1" is US).
func ISOForDialCode(dialCode string) string {
	return isoByDialCode[dialCode]
}

func buildISOByDialCode() map[string]string {
	out := map[string]string{}
	for iso, dial := range dialCodeByISO {
		if existing, ok := out[dial]; !ok || iso < existing {
			out[dial] = iso
		}
	}
	for dial, iso := range preferredISO {
		if dialCodeByISO[iso] == dial {
			out[dial] = iso
		}
	}
	return out
}

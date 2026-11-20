package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Locale files: the word lists of the masking locales, and new locales with
// their formats, in locales/<CODE>.json next to policies/ (for the whole
// installation). NL, DE and UK are built in: their files only change the word
// lists, their formats (phone, postcode, IBAN, national ID with check digits)
// are code. A new locale describes its formats with patterns: # is a digit,
// @ a capital letter, anything else is written as it is. The program never
// depends on the files: without a (valid) file a built-in locale uses its
// built-in lists, and a new locale is not available.

const localeVersion = 1

// builtinLocales are the locales whose formats are code.
var builtinLocales = []string{"NL", "DE", "UK"}

type Locale struct {
	Help           string   `json:"_help,omitempty"` // for the reader of the file; ignored
	Version        int      `json:"version"`
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	BuiltinFormats bool     `json:"builtin_formats,omitempty"`
	Aliases        []string `json:"aliases"`
	FirstNames     []string `json:"first_names"`
	LastNames      []string `json:"last_names"`
	Streets        []string `json:"streets"`
	Cities         []string `json:"cities"`
	CompanyWords   []string `json:"company_words"`
	CompanyForms   []string `json:"company_forms"`
	// built-in locales: bank codes for fake IBANs (NL 4 letters, DE 8 digits,
	// UK 4 letters) and the UK postcode areas
	BankCodes     []string       `json:"bank_codes,omitempty"`
	PostcodeAreas []string       `json:"postcode_areas,omitempty"`
	Formats       *LocaleFormats `json:"formats,omitempty"`
	Scrub         []LocaleScrub  `json:"scrub,omitempty"`

	Source      string `json:"-"` // "built-in" or the file
	Fingerprint string `json:"-"`
}

type LocaleFormats struct {
	Phone              string       `json:"phone"`
	PhoneInternational string       `json:"phone_international,omitempty"`
	Postcode           string       `json:"postcode"`
	HouseNumber        string       `json:"house_number,omitempty"` // "1-250"
	Address            string       `json:"address,omitempty"`      // "{street} {number}, {postcode} {city}"
	IBAN               *LocaleIBAN  `json:"iban,omitempty"`
	NationalID         *LocaleNatID `json:"national_id,omitempty"`
}

type LocaleIBAN struct {
	Country string   `json:"country"`
	Banks   []string `json:"banks,omitempty"`
	BBAN    string   `json:"bban"` // pattern, {bank} = one of Banks
}

type LocaleNatID struct {
	Pattern string `json:"pattern"`
	Check   string `json:"check"` // none, luhn, nl_bsn, de_steuer_id
}

// LocaleScrub: a pattern (PostgreSQL regular expression) that scrub also looks
// for in free text in this locale, and the method for what it finds.
type LocaleScrub struct {
	Pattern string `json:"pattern"`
	As      string `json:"as"`
}

var natIDChecks = map[string]int{"none": -1, "luhn": -2, "nl_bsn": 9, "de_steuer_id": 11} // > 0: digits needed

// scrubAs: what a locale's scrub pattern can be masked as.
var scrubAs = map[string]bool{
	"fake_phone": true, "fake_postcode": true, "fake_iban": true, "fake_national_id": true, "fake_email": true,
	"fake_street": true, "fake_city": true, "fake_full_name": true, "fake_ip": true, "partial": true, "hash": true, "type4type": true,
}

// LocaleSet is the set of locales of an installation.
type LocaleSet struct {
	Dir    string
	byCode map[string]*Locale
	Notes  []string // for the log: written, loaded, ignored files
}

// localeDir: the locales folder next to the policy folder.
func localeDir(policyDir string) string { return filepath.Join(filepath.Dir(policyDir), "locales") }

// Codes lists the usable locales (built-in first, then new ones), and neutral.
func (s *LocaleSet) Codes() []string {
	out := append([]string(nil), builtinLocales...)
	if s == nil {
		return append(out, "neutral")
	}
	var extra []string
	for c := range s.byCode {
		if !isBuiltinLocale(c) {
			extra = append(extra, c)
		}
	}
	sort.Strings(extra)
	return append(append(out, extra...), "neutral")
}

// Get returns a locale (nil for neutral or an unknown code).
func (s *LocaleSet) Get(code string) *Locale {
	if s == nil {
		return builtinLocale(code)
	}
	return s.byCode[code]
}

// Known: the locale can be used (neutral always).
func (s *LocaleSet) Known(code string) bool {
	return code == "neutral" || s.Get(code) != nil
}

// Custom lists the locales that are not built in, sorted.
func (s *LocaleSet) Custom() []*Locale {
	var out []*Locale
	if s == nil {
		return nil
	}
	for c, l := range s.byCode {
		if !isBuiltinLocale(c) {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

func isBuiltinLocale(code string) bool {
	for _, b := range builtinLocales {
		if b == code {
			return true
		}
	}
	return false
}

// builtinLocale is the built-in data of NL, DE or UK (nil otherwise).
func builtinLocale(code string) *Locale {
	l := &Locale{Version: localeVersion, Code: code, BuiltinFormats: true, Source: "built-in"}
	switch code {
	case "NL":
		l.Name = "Nederland"
		l.FirstNames, l.LastNames, l.Streets, l.Cities = nlFirstNames, nlLastNames, nlStreets, nlCities
		l.BankCodes = nlBanks
	case "DE":
		l.Name = "Deutschland"
		l.FirstNames, l.LastNames, l.Streets, l.Cities = deFirstNames, deLastNames, deStreets, deCities
		l.BankCodes = deBankCodes
	case "UK":
		l.Name = "United Kingdom"
		l.FirstNames, l.LastNames, l.Streets, l.Cities = ukFirstNames, ukLastNames, ukStreets, ukCities
		l.BankCodes, l.PostcodeAreas = ukBankCodes, ukPostcodeAreas
	default:
		return nil
	}
	l.Aliases = localeAliases[code]
	l.CompanyWords, l.CompanyForms = companyWords[code], companyForms[code]
	l.Help = "Built-in locale: only the word lists (and bank codes) can be changed here; its formats " +
		"(phone, postcode, IBAN, national ID) are built in. For a new locale use New locale... in the Masking tab, " +
		"do not copy this file."
	l.Fingerprint = localeFingerprint(l)
	return l
}

func localeFingerprint(l *Locale) string {
	b, _ := json.Marshal(l)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// LoadLocales reads the locale files in dir. The first time (no folder yet)
// the built-in locales are written there.
func LoadLocales(dir string) *LocaleSet {
	s := &LocaleSet{Dir: dir, byCode: map[string]*Locale{}}
	for _, c := range builtinLocales {
		s.byCode[c] = builtinLocale(c)
	}
	first := false
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := mkdirData(dir); err != nil {
			s.Notes = append(s.Notes, "could not create "+dir+": "+err.Error()+"; the built-in lists are used")
			return s
		}
		first = true
	}
	// A missing NL, DE or UK file (first run, emptied folder, deleted file) is
	// written with the built-in lists; an existing file is never overwritten.
	var written []string
	for _, c := range builtinLocales {
		path := filepath.Join(dir, c+".json")
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		b, _ := json.MarshalIndent(builtinLocale(c), "", "  ")
		if err := writeDataFile(path, append(b, '\n')); err != nil {
			s.Notes = append(s.Notes, "could not write "+c+".json: "+err.Error())
			continue
		}
		written = append(written, c+".json")
	}
	switch {
	case first && len(written) > 0:
		s.Notes = append(s.Notes, fmt.Sprintf("First run: wrote %s to %s (edit them to change the word lists; "+
			"New locale... in the Masking tab adds a locale; Reload policy reads them again)", strings.Join(written, ", "), dir))
	case len(written) > 0:
		verb := "was"
		if len(written) > 1 {
			verb = "were"
		}
		s.Notes = append(s.Notes, fmt.Sprintf("%s %s missing: written again with the built-in lists to %s", strings.Join(written, ", "), verb, dir))
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(files)
	var loaded, failed []string
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f), "._") {
			continue // macOS
		}
		l, err := readLocale(f)
		if err != nil {
			code := strings.ToUpper(strings.TrimSuffix(filepath.Base(f), ".json"))
			failed = append(failed, code)
			if isBuiltinLocale(code) {
				s.Notes = append(s.Notes, fmt.Sprintf("%s: %v; the built-in lists of %s are used", filepath.Base(f), err, code))
			} else {
				s.Notes = append(s.Notes, fmt.Sprintf("%s: %v; locale %s is not available", filepath.Base(f), err, code))
			}
			continue
		}
		s.byCode[l.Code] = l
		loaded = append(loaded, l.Code)
	}
	for _, c := range builtinLocales {
		if s.byCode[c].Source == "built-in" && !contains(loaded, c) && !contains(failed, c) {
			s.Notes = append(s.Notes, fmt.Sprintf("no %s.json could be used: the built-in lists of %s are used", c, c))
		}
	}
	if len(loaded) > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("Locales from %s: %s", dir, strings.Join(loaded, ", ")))
	}
	return s
}

var (
	reLocaleCode = regexp.MustCompile(`^[A-Z]{2,3}$`)
	reRange      = regexp.MustCompile(`^([0-9]{1,6})-([0-9]{1,6})$`)
)

func readLocale(path string) (*Locale, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var l Locale
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	if l.Version > localeVersion {
		return nil, fmt.Errorf("made by a newer pgTestBuilder (locale version %d)", l.Version)
	}
	if err := l.validate(strings.TrimSuffix(filepath.Base(path), ".json")); err != nil {
		return nil, err
	}
	l.Source = path
	l.Fingerprint = localeFingerprint(&l)
	return &l, nil
}

func (l *Locale) validate(fileCode string) error {
	if !reLocaleCode.MatchString(l.Code) {
		return fmt.Errorf("code %q: 2 or 3 capital letters", l.Code)
	}
	if l.Code != fileCode {
		return fmt.Errorf("code %s does not match the file name (%s.json)", l.Code, l.Code)
	}
	lists := []struct {
		name string
		list []string
	}{{"first_names", l.FirstNames}, {"last_names", l.LastNames}, {"streets", l.Streets},
		{"cities", l.Cities}, {"company_words", l.CompanyWords}, {"company_forms", l.CompanyForms}}
	for _, x := range lists {
		name, list := x.name, x.list
		if len(nonEmpty(list)) == 0 {
			return fmt.Errorf("%s is empty", name)
		}
		if len(nonEmpty(list)) != len(list) {
			return fmt.Errorf("%s has an empty entry", name)
		}
	}
	for i, a := range l.Aliases {
		l.Aliases[i] = strings.ToUpper(strings.TrimSpace(a))
	}
	builtin := isBuiltinLocale(l.Code)
	if builtin {
		if !l.BuiltinFormats {
			return fmt.Errorf("%s is a built-in locale: \"builtin_formats\": true is required (its formats are built in)", l.Code)
		}
		if l.Formats != nil {
			return fmt.Errorf("%s is a built-in locale: its formats are built in, remove the \"formats\" section", l.Code)
		}
		re := map[string]string{"NL": `^[A-Z]{4}$`, "DE": `^[0-9]{8}$`, "UK": `^[A-Z]{4}$`}[l.Code]
		if len(l.BankCodes) == 0 {
			return fmt.Errorf("bank_codes is empty")
		}
		for _, c := range l.BankCodes {
			if !regexp.MustCompile(re).MatchString(c) {
				return fmt.Errorf("bank code %q: %s needs %s", c, l.Code, map[string]string{"NL": "4 capital letters", "DE": "8 digits", "UK": "4 capital letters"}[l.Code])
			}
		}
		if l.Code == "UK" {
			if len(l.PostcodeAreas) == 0 {
				return fmt.Errorf("postcode_areas is empty")
			}
			for _, a := range l.PostcodeAreas {
				if !regexp.MustCompile(`^[A-Z]{1,2}$`).MatchString(a) {
					return fmt.Errorf("postcode area %q: 1 or 2 capital letters", a)
				}
			}
		}
	} else {
		if l.BuiltinFormats {
			return fmt.Errorf("only NL, DE and UK have built-in formats (copied from one of them? " +
				"Use New locale... in the Masking tab: it makes a file with a formats section)")
		}
		if len(l.BankCodes) > 0 || len(l.PostcodeAreas) > 0 {
			return fmt.Errorf("bank_codes and postcode_areas are for the built-in locales; use formats.iban.banks")
		}
		f := l.Formats
		if f == nil {
			return fmt.Errorf("\"formats\" is missing (phone and postcode at least; " +
				"New locale... in the Masking tab makes a file with one)")
		}
		if !isPattern(f.Phone) {
			return fmt.Errorf("formats.phone %q: a pattern with # (digit) or @ (capital letter) is needed", f.Phone)
		}
		if f.PhoneInternational != "" && !isPattern(f.PhoneInternational) {
			return fmt.Errorf("formats.phone_international %q: no # or @", f.PhoneInternational)
		}
		if !isPattern(f.Postcode) {
			return fmt.Errorf("formats.postcode %q: a pattern with # (digit) or @ (capital letter) is needed", f.Postcode)
		}
		if f.HouseNumber != "" {
			m := reRange.FindStringSubmatch(f.HouseNumber)
			if m == nil || atoi(m[1]) < 0 || atoi(m[2]) < atoi(m[1]) {
				return fmt.Errorf("formats.house_number %q: a range such as 1-250", f.HouseNumber)
			}
		}
		if f.Address != "" {
			rest := f.Address
			for _, t := range []string{"{street}", "{number}", "{postcode}", "{city}"} {
				rest = strings.ReplaceAll(rest, t, "")
			}
			if strings.ContainsAny(rest, "{}") {
				return fmt.Errorf("formats.address %q: only {street}, {number}, {postcode} and {city} can be used", f.Address)
			}
		}
		if ib := f.IBAN; ib != nil {
			if !regexp.MustCompile(`^[A-Z]{2}$`).MatchString(ib.Country) {
				return fmt.Errorf("formats.iban.country %q: 2 capital letters (ISO country code)", ib.Country)
			}
			if strings.Contains(ib.BBAN, "{bank}") != (len(ib.Banks) > 0) {
				return fmt.Errorf("formats.iban: use {bank} in bban together with a list of banks (or neither)")
			}
			for _, bk := range ib.Banks {
				if !regexp.MustCompile(`^[A-Z0-9]+$`).MatchString(bk) {
					return fmt.Errorf("formats.iban.banks %q: capital letters and digits only", bk)
				}
			}
			chars := strings.ReplaceAll(ib.BBAN, "{bank}", "")
			if !regexp.MustCompile(`^[A-Z0-9#@]*$`).MatchString(chars) || !isPattern(ib.BBAN) {
				return fmt.Errorf("formats.iban.bban %q: #, @, capital letters, digits and {bank} only", ib.BBAN)
			}
			n := len(chars)
			if len(ib.Banks) > 0 {
				n += len(ib.Banks[0])
			}
			if n+4 > 34 {
				return fmt.Errorf("formats.iban: an IBAN has at most 34 characters")
			}
		}
		if id := f.NationalID; id != nil {
			need, ok := natIDChecks[id.Check]
			if !ok {
				return fmt.Errorf("formats.national_id.check %q: none, luhn, nl_bsn or de_steuer_id", id.Check)
			}
			digits := strings.Count(id.Pattern, "#")
			switch {
			case !isPattern(id.Pattern):
				return fmt.Errorf("formats.national_id.pattern %q: no # or @", id.Pattern)
			case need > 0 && (digits != need || strings.Contains(id.Pattern, "@")):
				return fmt.Errorf("formats.national_id: check %s needs a pattern with exactly %d # and no @", id.Check, need)
			case need == -2 && digits < 2:
				return fmt.Errorf("formats.national_id: check luhn needs at least 2 # in the pattern")
			}
		}
	}
	for i, sc := range l.Scrub {
		if strings.TrimSpace(sc.Pattern) == "" {
			return fmt.Errorf("scrub %d: empty pattern", i+1)
		}
		if !scrubAs[sc.As] {
			return fmt.Errorf("scrub %d: \"as\": %q is not a method for free text (e.g. fake_phone, fake_postcode, fake_national_id)", i+1, sc.As)
		}
	}
	return nil
}

func isPattern(p string) bool { return strings.ContainsAny(p, "#@") }

func nonEmpty(list []string) []string {
	var out []string
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// ---------------------------------------------------------------- new locale file

// The file New locale... writes: placeholders in every list, default formats
// and a help text per part (fields starting with _ are ignored when loading).
type localeTemplate struct {
	Help         string                `json:"_help"`
	Version      int                   `json:"version"`
	Code         string                `json:"code"`
	Name         string                `json:"name"`
	Aliases      []string              `json:"aliases"`
	HelpLists    string                `json:"_help_lists"`
	FirstNames   []string              `json:"first_names"`
	LastNames    []string              `json:"last_names"`
	Streets      []string              `json:"streets"`
	Cities       []string              `json:"cities"`
	CompanyWords []string              `json:"company_words"`
	CompanyForms []string              `json:"company_forms"`
	Formats      localeFormatsTemplate `json:"formats"`
	HelpScrub    string                `json:"_help_scrub"`
	Scrub        []LocaleScrub         `json:"scrub"`
}

type localeFormatsTemplate struct {
	Help               string              `json:"_help"`
	Phone              string              `json:"phone"`
	PhoneInternational string              `json:"phone_international"`
	Postcode           string              `json:"postcode"`
	HouseNumber        string              `json:"house_number"`
	Address            string              `json:"address"`
	HelpIBAN           string              `json:"_help_iban"`
	NationalID         localeNatIDTemplate `json:"national_id"`
}

type localeNatIDTemplate struct {
	Help    string `json:"_help"`
	Pattern string `json:"pattern"`
	Check   string `json:"check"`
}

// NewLocaleFile writes locales/<code>.json for a new locale and returns its path.
func NewLocaleFile(dir, code, name string, set *LocaleSet) (string, error) {
	code, name = strings.ToUpper(strings.TrimSpace(code)), strings.TrimSpace(name)
	switch {
	case !reLocaleCode.MatchString(code):
		return "", fmt.Errorf("code %q: 2 or 3 capital letters, e.g. KE", code)
	case isBuiltinLocale(code) || set.Get(code) != nil:
		return "", fmt.Errorf("locale %s already exists", code)
	case name == "":
		return "", fmt.Errorf("a name is needed, e.g. Kenya")
	}
	path := filepath.Join(dir, code+".json")
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists (perhaps with an error, see the Log); edit or remove it first", path)
	}
	ph := func(word string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("%s%d", word, i+1)
		}
		return out
	}
	t := localeTemplate{
		Help: "New locale " + code + ". Replace every placeholder (Firstname1, Street1, ...) with real values of the country " +
			"and adapt the formats; then click Reload policy in the Masking tab. Fields starting with _ are help texts.",
		Version: localeVersion, Code: code, Name: name,
		Aliases: []string{code, strings.ToUpper(name)},
		HelpLists: "aliases: how the country is written in a country column (for locale_from), in capitals. " +
			"The lists: as many values as you like, at least one each; more values give more variety. " +
			"company_forms: legal forms such as Ltd or B.V.; repeat one to make it more common.",
		FirstNames: ph("Firstname", 10), LastNames: ph("Lastname", 10), Streets: ph("Street", 10), Cities: ph("City", 10),
		CompanyWords: ph("Companyword", 5), CompanyForms: ph("LegalForm", 3),
		Formats: localeFormatsTemplate{
			Help: "Patterns: # = a digit, @ = a capital letter, anything else is written as it is. phone and postcode are " +
				"required; phone_international is used when the original starts with +; house_number is a range; " +
				"address uses {street} {number} {postcode} {city}.",
			Phone: "0## ### ####", PhoneInternational: "+00 ## ### ####", Postcode: "#####", HouseNumber: "1-250",
			Address: "{street} {number}, {postcode} {city}",
			HelpIBAN: `Optional, only for countries with IBANs: add "iban": { "country": "` + code[:2] +
				`", "banks": ["1234"], "bban": "{bank}##########" } (bban: the account part as a pattern, {bank} = one of banks; ` +
				`the IBAN check digits are made by the program). Without iban a fake IBAN is Dutch.`,
			NationalID: localeNatIDTemplate{
				Help:    "pattern of the national ID number; check: none, luhn (last digit), nl_bsn (9 #) or de_steuer_id (11 #).",
				Pattern: "#########", Check: "none",
			},
		},
		HelpScrub: `Optional: PostgreSQL regular expressions that free text is also searched for, e.g. ` +
			`{ "pattern": "\m07[0-9]{2} ?[0-9]{6}\M", "as": "fake_phone" }; ` +
			`as: fake_phone, fake_postcode, fake_national_id, fake_iban, fake_email, fake_street, fake_city, fake_full_name, ` +
			`fake_ip, partial, hash, type4type.`,
		Scrub: []LocaleScrub{},
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return "", err
	}
	if err := mkdirData(dir); err != nil {
		return "", err
	}
	if err := writeDataFile(path, append(b, '\n')); err != nil {
		return "", err
	}
	return path, nil
}

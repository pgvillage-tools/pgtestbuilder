package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A masking policy is shared across databases: which columns count as
// sensitive (detectors), which method goes with each category, and the default
// locale for fake values. See docs/design/masking-design.md.

const policyVersion = 1

type CategoryRule struct {
	Method  string         `json:"method"`
	Options map[string]any `json:"options,omitempty"`
}

type NameDetector struct {
	Pattern      string `json:"pattern"`                 // regular expression on the column name (case-insensitive)
	TablePattern string `json:"table_pattern,omitempty"` // optional: only in tables whose name matches
	Types        string `json:"types,omitempty"`         // optional: only for these type families, e.g. "text,number"
	Category     string `json:"category"`

	re, tableRe *regexp.Regexp
}

type ContentDetector struct {
	Detector string  `json:"detector"` // email, iban, bsn, phone_nl, postcode_nl, ip, credit_card, license_plate_nl
	Category string  `json:"category"`
	MinShare float64 `json:"min_share"` // share of sampled non-empty values that must match
}

type MaskPolicy struct {
	Version    int    `json:"version"`
	Name       string `json:"name"`
	Locale     string `json:"locale"`
	SampleRows int    `json:"sample_rows"`
	// FallbackMethod (e.g. "type4type"): what Apply suggestions gives a
	// sensitive-looking column whose category method does not fit it ("" = none).
	FallbackMethod   string                  `json:"fallback_method,omitempty"`
	Categories       map[string]CategoryRule `json:"categories"`
	NameDetectors    []NameDetector          `json:"name_detectors"`
	ContentDetectors []ContentDetector       `json:"content_detectors"`
	Dictionaries     map[string][]string     `json:"dictionaries"`
	// StrictPrivacy (1.5.0): the strict privacy mode of the release check (see
	// release.go): Detect required, no changes since, an explicit decision for every
	// copied column, a reason for partial masking, and "possibly sensitive" columns.
	StrictPrivacy bool `json:"strict_privacy,omitempty"`
	// PossiblyFloor: in strict mode, detector hits below a detector's share but at
	// least this many values and this share make a column "possibly sensitive".
	PossiblyFloor *PossiblyFloor `json:"possibly_sensitive_floor,omitempty"`
	// SampleTextChars: how much of a text value Detect reads (0 = 4,000).
	SampleTextChars int `json:"sample_text_chars,omitempty"`

	Path     string   `json:"-"` // where it was loaded from
	Extended []string `json:"-"` // detectors of a later version added in memory (see LoadPolicy)
	Created  bool     `json:"-"` // written just now with the built-in defaults (first run)
	// Locales: the locale files next to the policy folder (locales/), read
	// together with the policy; nil = the built-in NL, DE and UK.
	Locales *LocaleSet `json:"-"`
}

// PossiblyFloor is the floor for "possibly sensitive" (strict privacy mode).
type PossiblyFloor struct {
	MinValues int     `json:"min_values"`
	MinShare  float64 `json:"min_share"`
}

// possiblyFloor gives the floor of the policy, or the default (3 values and 1%).
func (p *MaskPolicy) possiblyFloor() PossiblyFloor {
	if p != nil && p.PossiblyFloor != nil {
		return *p.PossiblyFloor
	}
	return PossiblyFloor{MinValues: 3, MinShare: 0.01}
}

// textChars: how much of a text value Detect reads.
func (p *MaskPolicy) textChars() int {
	if p != nil && p.SampleTextChars > 0 {
		return p.SampleTextChars
	}
	return sampleTextChars
}

// sensitiveTextDetector (1.5.0): free text about health, personnel and money, by
// name; with the default free_text method (lorem) it is replaced completely.
var sensitiveTextDetector = NameDetector{
	Pattern: `(^|_)(diagnose|diagnoses|diagnosis|behandeling|behandelingen|medisch|medische|verzuim|ziekte|ziekmelding|` +
		`beoordeling|beoordelingen|functioneringsgesprek|beoordelingsgesprek|schuld|schulden|beslag|loonbeslag|` +
		`treatment|medical|sick_?leave|sickness|illness|appraisal|performance_?review|debt|debts|garnishment|` +
		`befund|behandlung|medizinisch|krankheit|krankmeldung|beurteilung|pf[aä]ndung)($|_)`,
	Types:    "text",
	Category: "free_text",
}

// usernameDetector (1.4.3): logins, by exact column names only, so login_ip,
// last_login or user_id stay what they are. A policy file without a username
// detector gets it when loaded (see LoadPolicy).
var usernameDetector = NameDetector{
	Pattern:  `^(username|user_?name|login|login_?name|loginnaam|gebruikersnaam|account_?name|benutzername|nom_?d_?utilisateur)$`,
	Types:    "text",
	Category: "username",
}

// Detectors added after the first version (policy extension 2026-11): see
// ExtendPolicy for adding them to an existing policy file.
const (
	// ID documents: exact names, so passport_country or document_type stay readable.
	idDocuments = `^(document_?(number|nr|no|nummer)|passport_?(number|nr|no)?|paspoort_?(nummer|nr)?|id_?card_?(number|nr|no)?|identity_?card_?(number|nr|no)?|identiteitsbewijs_?(nummer|nr)?|rijbewijs_?(nummer|nr)?|driv(ing|ers?)_?licen[cs]e_?(number|nr|no)?)$`
	// Names of persons with a prefix; exact names, so product_name or company_name stay readable.
	namesWithPrefix = `^(third_?party_?name|other_?party_?name|tegenpartij|driver_?name|contact_?person|partner_?name|employee_?name|customer_?name|person_?name|patient_?name|beneficiary|begunstigde)$`
	// A complete address in one column (street, number and town).
	fullAddress = `^(from|to|home|visit|visiting|delivery|postal|bezoek|woon|post)_?(address|adres)$`
	// Pay amounts, only in pay-related tables (net_weight in a product table is not pay).
	payAmounts = `(^|_)(gross|net|bruto|netto|pension|pensioen|bonus|loonheffing|gross_?pay|net_?pay)($|_)`
	payTables  = `(payslip|payroll|salar|salaris|loon|contract)`
	// More free text fields.
	freeTextExtra = `reasons?|reden|summary|samenvatting|feedback|explanation|motivation|motivatie|evaluation|beoordeling`
)

// German, French and extra English names (locales BE, DE, UK; added 2026-11).
const (
	intlEmail       = `courriel|adresse_?e_?mail|e_?mail_?adresse`
	intlFirstName   = `vorname|vornamen|rufname|pr[eé]noms?`
	intlLastName    = `nachname|familienname|zuname|nom_?de_?famille|nom_?famille`
	intlFullName    = `^(nom|nom_?complet|vollst[aä]ndiger_?name)$`
	personsIntl     = `(^|_)(kunden?|mitarbeiter(innen)?|personen|benutzer|mitglieder|lieferanten|clients?|employ[eé]s?|personnes?|utilisateurs?|membres?|fournisseurs?|patients?)$`
	intlPhone       = `telefon|telefonnummer|tel_?nummer|handy|handynummer|mobilnummer|mobiltelefon|t[eé]l[eé]phone|num[eé]ro_?de_?t[eé]l[eé]phone|portable`
	intlAddress     = `^(adresse|anschrift|wohnadresse|lieferadresse|rechnungsadresse|adresse_?postale|adresse_?compl[eè]te|full_?address|complete_?address)$`
	intlStreet      = `stra(ss|ß)e|stra(ss|ß)enname|rue|nom_?de_?rue`
	intlHouseNumber = `hausnummer|hausnr|haus_?nr|num[eé]ro_?de_?(rue|maison)|building_?number`
	intlPostcode    = `plz|postleitzahl|code_?postal`
	intlCity        = `ort|wohnort|stadt|gemeinde|ville|localit[eé]|commune`
	intlBirthDate   = `geburtsdatum|geburtstag|date_?de_?naissance|naissance`
	nationalIDs     = `rijksregisternummer|rijksregister_?(nr|nummer)|rrn|insz|niss|num[eé]ro_?national|national_?(number|nr|id)|national_?insurance_?(number|no|nr)|ni_?(number|no|nr)|nino|steuer_?id|steuer_?identifikations_?nummer|steueridentifikationsnummer|steuer_?nr|idnr|ssn|social_?security_?(number|no|nr)`
	intlIBAN        = `kontonummer|bankkonto|bankverbindung|num[eé]ro_?de_?compte|compte_?bancaire`
	intlSalary      = `gehalt|lohn|einkommen|bruttogehalt|nettogehalt|salaire|revenu|r[eé]mun[eé]ration`
	intlGender      = `geschlecht|sexe`
	intlSecret      = `passwort|kennwort|mot_?de_?passe`
	intlPlate       = `kennzeichen|kfz_?kennzeichen|nummernschild|plaque|plaque_?d_?immatriculation|immatriculation|nummerplaat|vehicle_?registration|vrm|registration_?plate`
	intlFreeText    = `bemerkung|bemerkungen|notiz|notizen|kommentar|kommentare|beschreibung|anmerkung|anmerkungen|remarques?|commentaires?|observations?`
	intlIDDocuments = `^(reisepass_?nummer|ausweis_?nummer|personalausweis_?nummer|personalausweis|num[eé]ro_?(de_?)?passeport|passeport|carte_?d_?identit[eé]|num[eé]ro_?carte_?identit[eé])$`
)

// Local column names of the pgdemo country templates that the lists above
// missed (added 2026-11): card holders, the other party of an accident,
// card numbers, trip addresses, German compound words, forename and pay.
const (
	intlHolder       = `titulaire|titulaire_?(de_?)?(la_?)?carte|titulaire_?du_?compte|karten_?inhaber|konto_?inhaber|kaart_?houder`
	intlThirdParty   = `^(nom_?(du_?)?tiers|nom_?(de_?la_?)?partie_?adverse|gegner_?name|name_?(des_?)?gegners|unfall_?gegner|naam_?tegenpartij)$`
	intlCardNumber   = `num[eé]ro_?(de_?)?carte|karten_?nummer|karten_?nr`
	intlTripAddress  = `^(adresse_?(de_?)?(d[eé]part|arriv[eé]e|domicile|livraison|facturation)|(start|ziel|wohn|liefer|rechnungs|heim|abfahrts|ankunfts)_?adresse|(start|end|home|pickup|drop_?off)_?address)$`
	intlFreeTextDE   = `(beschreibung|begr[uü]e?ndung|zusammenfassung|bemerkung|anmerkung)$`
	intlForename     = `forenames?|christian_?name`
	intlPayAmounts   = `(^|_)(brutto|netto|lohnsteuer|rentenbeitrag|sozialabgaben|bedrijfsvoorheffing|paye|paye_?tax|income_?tax)($|_)`
	intlSalaryCompos = `(monats|jahres|brutto|netto|grund)_?gehalt|(maand|jaar|uur)_?loon`
)

// Company names (added 2026-11): a column named like a company name, or the
// name column of a table of companies; content detection also recognises
// values that end in a legal form (B.V., GmbH, Ltd, ...), so customers.name
// with mostly companies becomes company_name instead of full_name.
const (
	companyNames = `^(company|bedrijf|firma|unternehmen|entreprise|soci[eé]t[eé]|employer|werkgever|arbeitgeber|employeur)$` +
		`|(^|_)(company_?name|bedrijfs_?naam|handels_?naam|statutaire_?naam|firmen_?name|unternehmens_?name|raison_?sociale|` +
		`nom_?(de_?l_?)?entreprise|nom_?(de_?la_?)?soci[eé]t[eé]|organi[sz]ation_?name|organisatie_?naam|business_?name|` +
		`trading_?name|legal_?name|registered_?name|employer_?name)$`
	companyTables = `(^|_)(supplier|leverancier|lieferant|fournisseur|vendor|compan(y|ie)|bedrijf|firma|firmen|unternehmen|` +
		`entreprise|soci[eé]t[eé]|organi[sz]ation|organisatie|manufacturer|fabrikant|hersteller|carrier|vervoerder|` +
		`bank|insurer|verzekeraar|employer|werkgever)(s|en|n|es)?$`
	// The contact person of a company (not caught by the person table patterns).
	contactNames = `^(contact_?name|contact_?person_?name|contactpersoon|contactpersoon_?naam|ansprechpartner|` +
		`ansprech_?partner_?name|personne_?de_?contact|nom_?du_?contact)$`
)

// DefaultPolicy is written to policies/default.json when that file does not exist.
func DefaultPolicy() *MaskPolicy {
	w := func(alts string) string { return `(^|_)(` + alts + `)($|_)` }
	// Table names that hold persons: the name must end with such a word (customers,
	// crm_klanten), so customer_segments or product_categories do not count.
	persons := `(^|_)(customer|client|klant|employee|medewerker|person|persoon|personen|contact|user|gebruiker|member|lid|leden|patient|student|leerling|author|auteur|supplier|leverancier|citizen|burger|relatie|account)(s|en)?$`
	return &MaskPolicy{
		Version:    policyVersion,
		Name:       "default",
		Locale:     "NL",
		SampleRows: 1000,
		Categories: map[string]CategoryRule{
			"email":         {Method: "fake_email"},
			"first_name":    {Method: "fake_first_name"},
			"last_name":     {Method: "fake_last_name"},
			"full_name":     {Method: "fake_full_name"},
			"phone":         {Method: "fake_phone"},
			"street":        {Method: "fake_street"},
			"house_number":  {Method: "fake_house_number"},
			"postcode":      {Method: "fake_postcode"},
			"city":          {Method: "fake_city"},
			"birth_date":    {Method: "date_shift", Options: map[string]any{"days": 30}},
			"bsn":           {Method: "fake_bsn"},
			"iban":          {Method: "fake_iban"},
			"credit_card":   {Method: "partial", Options: map[string]any{"keep_last": 4}},
			"ip_address":    {Method: "fake_ip"},
			"salary":        {Method: "noise", Options: map[string]any{"percent": 10}},
			"gender":        {Method: "shuffle"},
			"secret":        {Method: "hash"},
			"license_plate": {Method: "partial", Options: map[string]any{"keep_last": 0}},
			"free_text":     {Method: "lorem"},                                           // 1.5.0: full replacement (was scrub)
			"json_pii":      {Method: "json", Options: map[string]any{"allow": []any{}}}, // 1.5.0: allowlist, empty = all replaced
			"id_document":   {Method: "key_map"},
			"national_id":   {Method: "fake_national_id"},
			"address":       {Method: "fake_address"},
			"company_name":  {Method: "fake_company"},
			"username":      {Method: "fake_username"},
		},
		NameDetectors: []NameDetector{
			usernameDetector,
			{Pattern: w(`e_?mail|e_?mail_?(adres|address)|mail_?(adres|address)|emailadres`), Category: "email"},
			{Pattern: w(intlEmail), Category: "email"},
			{Pattern: w(`first_?name|fname|given_?name|voornaam|voornamen|roepnaam|initials|voorletters`), Category: "first_name"},
			{Pattern: w(intlFirstName), Category: "first_name"},
			{Pattern: w(`last_?name|lname|surname|family_?name|achternaam|geslachtsnaam|tussenvoegsel`), Category: "last_name"},
			{Pattern: w(intlLastName), Category: "last_name"},
			{Pattern: companyNames, Types: "text", Category: "company_name"},
			{Pattern: `^(name|naam|nom|bezeichnung|display_?name)$`, TablePattern: companyTables, Types: "text", Category: "company_name"},
			{Pattern: `^(name|naam|full_?name|volledige_?naam|display_?name|contact_?name)$`, TablePattern: persons, Types: "text", Category: "full_name"},
			{Pattern: w(`card_?holder|card_?holder_?name|holder_?name|account_?holder|account_?holder_?name|rekeninghouder|tenaamstelling|ten_?name_?van`), Types: "text", Category: "full_name"},
			{Pattern: namesWithPrefix, Types: "text", Category: "full_name"},
			{Pattern: intlFullName, TablePattern: personsIntl, Types: "text", Category: "full_name"},
			{Pattern: w(`phone|phone_?(number|nr)|tel|telephone|telefoon|telefoonnummer|tel_?nr|mobile|mobiel|mobile_?phone|gsm|fax`), Category: "phone"},
			{Pattern: w(intlPhone), Category: "phone"},
			{Pattern: fullAddress, Types: "text", Category: "address"},
			{Pattern: intlAddress, Types: "text", Category: "address"},
			{Pattern: w(intlStreet), Types: "text", Category: "street"},
			{Pattern: w(`street|street_?name|straat|straatnaam|address_?line_?\d?|address|adres`), Types: "text", Category: "street"},
			{Pattern: w(`house_?(number|nr|no)|huisnummer|huisnr|huis_?nr`), Category: "house_number"},
			{Pattern: w(intlHouseNumber), Category: "house_number"},
			{Pattern: w(`postcode|postal_?code|post_?code|zip|zip_?code`), Types: "text", Category: "postcode"},
			{Pattern: w(intlPostcode), Category: "postcode"},
			{Pattern: w(`city|town|woonplaats|plaats|stad|plaatsnaam`), Types: "text", Category: "city"},
			{Pattern: w(intlCity), Types: "text", Category: "city"},
			{Pattern: w(`birth_?date|date_?of_?birth|dob|birthday|geboorte_?datum|geb_?datum|geboortedag`), Category: "birth_date"},
			{Pattern: w(intlBirthDate), Category: "birth_date"},
			{Pattern: w(`bsn|burgerservicenummer|sofi_?(nr|nummer)?|citizen_?service_?number`), Category: "bsn"},
			{Pattern: w(nationalIDs), Category: "national_id"},
			{Pattern: w(`iban|bank_?account|bank_?account_?(number|nr)|rekening_?nummer|rekeningnr|bankrekening`), Category: "iban"},
			{Pattern: w(intlIBAN), Category: "iban"},
			{Pattern: w(`credit_?card|creditcard|card_?number|cc_?number|kaartnummer`), Category: "credit_card"},
			{Pattern: w(`ip|ip_?address|ip_?adres|client_?ip|remote_?addr|remote_?ip`), Category: "ip_address"},
			{Pattern: w(`salary|salaris|wage|wages|loon|income|inkomen|bruto_?loon|netto_?loon`), Types: "number", Category: "salary"},
			{Pattern: payAmounts, TablePattern: payTables, Types: "number", Category: "salary"},
			{Pattern: w(intlSalary), Types: "number", Category: "salary"},
			{Pattern: w(`gender|geslacht|sex`), Category: "gender"},
			{Pattern: w(intlGender), Category: "gender"},
			{Pattern: w(`password|passwd|pwd|wachtwoord|password_?hash|secret|api_?key|token`), Types: "text", Category: "secret"},
			{Pattern: w(intlSecret), Types: "text", Category: "secret"},
			{Pattern: w(`kenteken|license_?plate|licence_?plate|number_?plate`), Category: "license_plate"},
			{Pattern: w(intlPlate), Category: "license_plate"},
			{Pattern: w(`notes?|comments?|remarks?|opmerkingen?|opmerking|toelichting|memo|body|message|bericht|description|omschrijving`), Types: "text", Category: "free_text"},
			{Pattern: w(freeTextExtra), Types: "text", Category: "free_text"},
			sensitiveTextDetector,
			{Pattern: idDocuments, Types: "text", Category: "id_document"},
			{Pattern: w(intlFreeText), Types: "text", Category: "free_text"},
			{Pattern: intlIDDocuments, Types: "text", Category: "id_document"},
			{Pattern: w(intlHolder), Types: "text", Category: "full_name"},
			{Pattern: intlThirdParty, Types: "text", Category: "full_name"},
			{Pattern: w(intlCardNumber), Category: "credit_card"},
			{Pattern: intlTripAddress, Types: "text", Category: "address"},
			{Pattern: intlFreeTextDE, Types: "text", Category: "free_text"},
			{Pattern: w(intlForename), Category: "first_name"},
			{Pattern: intlPayAmounts, TablePattern: payTables, Types: "number", Category: "salary"},
			{Pattern: w(intlSalaryCompos), Types: "number", Category: "salary"},
			{Pattern: contactNames, Types: "text", Category: "full_name"},
		},
		ContentDetectors: []ContentDetector{
			{Detector: "email", Category: "email", MinShare: 0.3},
			{Detector: "iban", Category: "iban", MinShare: 0.3},
			{Detector: "bsn", Category: "bsn", MinShare: 0.5},
			{Detector: "phone_nl", Category: "phone", MinShare: 0.3},
			{Detector: "postcode_nl", Category: "postcode", MinShare: 0.5},
			{Detector: "ip", Category: "ip_address", MinShare: 0.5},
			{Detector: "credit_card", Category: "credit_card", MinShare: 0.5},
			{Detector: "license_plate_nl", Category: "license_plate", MinShare: 0.6},
			{Detector: "phone_be", Category: "phone", MinShare: 0.3},
			{Detector: "phone_de", Category: "phone", MinShare: 0.3},
			{Detector: "phone_uk", Category: "phone", MinShare: 0.3},
			{Detector: "postcode_uk", Category: "postcode", MinShare: 0.5},
			{Detector: "national_id_be", Category: "national_id", MinShare: 0.5},
			{Detector: "national_id_de", Category: "national_id", MinShare: 0.5},
			{Detector: "national_id_uk", Category: "national_id", MinShare: 0.5},
			{Detector: "license_plate_be", Category: "license_plate", MinShare: 0.6},
			{Detector: "license_plate_de", Category: "license_plate", MinShare: 0.6},
			{Detector: "license_plate_uk", Category: "license_plate", MinShare: 0.6},
			{Detector: "company_name", Category: "company_name", MinShare: 0.4},
		},
		Dictionaries: map[string][]string{"NL": {"builtin:nl"}, "neutral": {"builtin:neutral"}},
	}
}

// compile prepares the regular expressions; it reports the first bad pattern.
func (p *MaskPolicy) compile() error {
	for i := range p.NameDetectors {
		d := &p.NameDetectors[i]
		re, err := regexp.Compile("(?i)" + d.Pattern)
		if err != nil {
			return fmt.Errorf("name detector %q: %w", d.Pattern, err)
		}
		d.re = re
		if d.TablePattern != "" {
			if d.tableRe, err = regexp.Compile("(?i)" + d.TablePattern); err != nil {
				return fmt.Errorf("table pattern %q: %w", d.TablePattern, err)
			}
		}
	}
	for _, c := range p.ContentDetectors {
		if contentDetectors[c.Detector] == nil {
			return fmt.Errorf("unknown content detector %q (known: %s)", c.Detector, strings.Join(contentDetectorNames(), ", "))
		}
	}
	for cat, r := range p.Categories {
		if methodByName(r.Method) == nil {
			return fmt.Errorf("category %s: unknown method %q", cat, r.Method)
		}
	}
	if p.FallbackMethod != "" {
		if mi := methodByName(p.FallbackMethod); mi == nil || isKeyMethod(p.FallbackMethod) ||
			p.FallbackMethod == "keep" || p.FallbackMethod == "not_sensitive" {
			return fmt.Errorf("fallback_method: %q is not a masking method that can be used as a fallback", p.FallbackMethod)
		}
	}
	return nil
}

// LoadPolicy reads a policy; when the file does not exist and it is the
// default policy, the built-in default is written there first.
func LoadPolicy(dir, name string) (*MaskPolicy, error) {
	if name == "" {
		name = "default"
	}
	path := filepath.Join(dir, name+".json")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && name == "default" {
		p := DefaultPolicy()
		if err := p.Save(path); err != nil {
			return nil, err
		}
		p.Path, p.Created = path, true
		p.Locales = LoadLocales(localeDir(dir))
		return p, p.compile()
	}
	if err != nil {
		return nil, err
	}
	var p MaskPolicy
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if p.Version > policyVersion {
		return nil, fmt.Errorf("%s was made by a newer pgTestBuilder (policy version %d)", filepath.Base(path), p.Version)
	}
	if p.SampleRows <= 0 {
		p.SampleRows = 1000
	}
	if p.Locale == "" {
		p.Locale = "NL"
	}
	// Categories that a policy file does not mention (e.g. added in a later
	// version) get the built-in default method.
	if p.Categories == nil {
		p.Categories = map[string]CategoryRule{}
	}
	for cat, r := range DefaultPolicy().Categories {
		if _, ok := p.Categories[cat]; !ok {
			p.Categories[cat] = r
		}
	}
	// Detectors of a later version that the file does not have yet: added in
	// memory (first, as in the defaults), the file itself is not changed.
	hasUser := false
	for _, d := range p.NameDetectors {
		if d.Category == "username" {
			hasUser = true
		}
	}
	if !hasUser {
		p.NameDetectors = append([]NameDetector{usernameDetector}, p.NameDetectors...)
		p.Extended = append(p.Extended, "name detector for logins (category username, method fake_username; new in 1.4.3)")
	}
	hasText := false
	for _, d := range p.NameDetectors {
		if d.Pattern == sensitiveTextDetector.Pattern {
			hasText = true
		}
	}
	if !hasText {
		p.NameDetectors = append(p.NameDetectors, sensitiveTextDetector)
		p.Extended = append(p.Extended, "name detector for medical, personnel and financial free text (category free_text; new in 1.5.0)")
	}
	p.Path = path
	if err := p.compile(); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	p.Locales = LoadLocales(localeDir(dir))
	return &p, nil
}

func (p *MaskPolicy) Save(path string) error {
	if err := mkdirData(filepath.Dir(path)); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := writeDataFile(tmp, append(b, '\n')); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------------------------------------------------------------- methods

// MethodInfo describes one masking method (the engine is in mask.go).
type MethodInfo struct {
	Name    string
	Label   string
	Types   []string // type families it fits: text, number, date, json, inet, any
	KeySafe bool     // allowed on key columns
	NoNull  bool     // not allowed on NOT NULL columns (method "null")
}

var maskMethods = []MethodInfo{
	{Name: "fake_first_name", Label: "Fake first name", Types: []string{"text"}},
	{Name: "fake_last_name", Label: "Fake last name", Types: []string{"text"}},
	{Name: "fake_full_name", Label: "Fake full name", Types: []string{"text"}},
	{Name: "fake_email", Label: "Fake email", Types: []string{"text"}},
	{Name: "fake_phone", Label: "Fake phone", Types: []string{"text"}},
	{Name: "fake_street", Label: "Fake street", Types: []string{"text"}},
	{Name: "fake_house_number", Label: "Fake house number", Types: []string{"text", "number"}},
	{Name: "fake_postcode", Label: "Fake postcode", Types: []string{"text"}},
	{Name: "fake_city", Label: "Fake city", Types: []string{"text"}},
	{Name: "fake_address", Label: "Fake address", Types: []string{"text"}},
	{Name: "fake_company", Label: "Fake company name", Types: []string{"text"}},
	{Name: "fake_username", Label: "Fake username (login)", Types: []string{"text"}},
	{Name: "fake_iban", Label: "Fake IBAN", Types: []string{"text"}},
	{Name: "fake_bsn", Label: "Fake BSN", Types: []string{"text", "number"}},
	{Name: "fake_national_id", Label: "Fake national ID (BSN / rijksregisternr / Steuer-ID / NI number)", Types: []string{"text", "number"}},
	{Name: "fake_ip", Label: "Fake IP address", Types: []string{"text", "inet"}},
	{Name: "partial", Label: "Partial (****1234)", Types: []string{"text"}},
	{Name: "hash", Label: "Hash", Types: []string{"text"}},
	{Name: "type4type", Label: "Type4Type (same type per character)", Types: []string{"text", "number"}},
	{Name: "null", Label: "NULL", Types: []string{"any"}, NoNull: true},
	{Name: "fixed", Label: "Fixed value", Types: []string{"any"}},
	{Name: "noise", Label: "Noise (± %)", Types: []string{"number"}},
	{Name: "date_shift", Label: "Date shift (± days)", Types: []string{"date"}},
	{Name: "date_truncate", Label: "Date truncate (year)", Types: []string{"date"}},
	{Name: "shuffle", Label: "Shuffle", Types: []string{"any"}},
	{Name: "scrub", Label: "Scrub free text", Types: []string{"text"}},
	{Name: "lorem", Label: "Filler text", Types: []string{"text"}},
	{Name: "json", Label: "JSON", Types: []string{"json"}},
	{Name: "key_map", Label: "Key: one-to-one map", Types: []string{"text", "number"}, KeySafe: true},
	{Name: "key_hash", Label: "Key: long hash", Types: []string{"text"}, KeySafe: true},
	{Name: "keep", Label: "Keep (not masked)", Types: []string{"any"}, KeySafe: true},
	{Name: "not_sensitive", Label: "Not sensitive", Types: []string{"any"}, KeySafe: true},
}

func methodByName(n string) *MethodInfo {
	for i := range maskMethods {
		if maskMethods[i].Name == n {
			return &maskMethods[i]
		}
	}
	return nil
}

func methodByLabel(l string) *MethodInfo {
	for i := range maskMethods {
		if maskMethods[i].Label == l {
			return &maskMethods[i]
		}
	}
	return nil
}

// typeFamilyOf maps a PostgreSQL type (format_type output) to a method type family.
func typeFamilyOf(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	if strings.HasSuffix(t, "[]") {
		return "array:" + typeFamilyOf(strings.TrimSuffix(t, "[]"))
	}
	base := t
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimSpace(base)
	switch {
	case base == "text" || base == "character varying" || base == "character" || base == "varchar" ||
		base == "char" || base == "citext" || base == "name" || base == "bpchar":
		return "text"
	case base == "smallint" || base == "integer" || base == "bigint" || base == "numeric" ||
		base == "decimal" || base == "real" || base == "double precision" || base == "money":
		return "number"
	case base == "date" || strings.HasPrefix(base, "timestamp"):
		return "date"
	case base == "json" || base == "jsonb":
		return "json"
	case base == "inet" || base == "cidr":
		return "inet"
	}
	return "other"
}

// elemFamily is the family of the elements of an array column ("" = no array).
func elemFamily(family string) string {
	if f, ok := strings.CutPrefix(family, "array:"); ok {
		return f
	}
	return ""
}

// MethodsFor lists the methods that fit a column. For an array column these are
// the methods of its element type (applied per element) plus the "any" methods.
func MethodsFor(family string, key, notNull bool) []*MethodInfo {
	var out []*MethodInfo
	if ef := elemFamily(family); ef != "" {
		for i := range maskMethods {
			m := &maskMethods[i]
			if m.Name == "key_map" || m.Name == "key_hash" || m.Name == "json" || (notNull && m.NoNull) {
				continue
			}
			if methodFits(m, ef) || methodFits(m, "array") {
				out = append(out, m)
			}
		}
		return out
	}
	for i := range maskMethods {
		m := &maskMethods[i]
		if key && !m.KeySafe {
			continue
		}
		if notNull && m.NoNull {
			continue
		}
		fits := false
		for _, t := range m.Types {
			if t == "any" || t == family {
				fits = true
			}
		}
		if fits {
			out = append(out, m)
		}
	}
	return out
}

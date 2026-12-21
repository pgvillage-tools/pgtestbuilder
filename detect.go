package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ColInfo is what the tool knows about one column for masking.
type ColInfo struct {
	Table, Column, Type, Family string
	Rel                         string // plain table name (Table may be "schema.table")
	NotNull                     bool
	Category                    string   // detected category ("" = not sensitive-looking)
	Reasons                     []string // why it was detected
	Key                         bool     // part of a primary key, unique key used by an FK, or an FK
	KeyReason                   string
	Sampled                     bool              // content detection ran on it
	JSONPaths                   map[string]string // JSON column: path where personal data was found → category
}

func (c *ColInfo) ID() string { return c.Table + "." + c.Column }

// rel is the plain table name (without the schema of a multi-schema catalog),
// for the table patterns of the policy.
func (c *ColInfo) rel() string {
	if c.Rel != "" {
		return c.Rel
	}
	return c.Table
}

// DetectColumns builds the column list with name-based detection and key
// information (no data is read). vfks are the virtual FKs of the profile.
func DetectColumns(cat *Catalog, pol *MaskPolicy, vfks []VirtualFK) map[string]*ColInfo {
	out := map[string]*ColInfo{}
	keys := keyColumns(cat, vfks)
	for _, tn := range cat.Names {
		t := cat.Tables[tn]
		for _, c := range t.Columns {
			ci := &ColInfo{Table: tn, Rel: t.Rel, Column: c.Name, Type: c.Type, Family: typeFamilyOf(c.Type), NotNull: c.NotNull}
			if r, ok := keys[ci.ID()]; ok {
				ci.Key, ci.KeyReason = true, r
			}
			if c.Generated == "" {
				detectByName(ci, pol)
			}
			out[ci.ID()] = ci
		}
	}
	return out
}

// keyColumns: "table.column" -> why it is a key column.
func keyColumns(cat *Catalog, vfks []VirtualFK) map[string]string {
	out := map[string]string{}
	add := func(table string, cols []string, why string) {
		for _, c := range cols {
			id := table + "." + c
			if _, ok := out[id]; !ok {
				out[id] = why
			}
		}
	}
	for _, tn := range cat.Names {
		add(tn, cat.Tables[tn].PK, "primary key")
	}
	for _, f := range cat.FKs {
		add(f.Child, f.ChildCols, "foreign key "+f.Name)
		if cat.Internal(f) {
			add(f.Parent, f.ParentCols, "referenced by foreign key "+f.Name)
		}
	}
	for _, v := range vfks {
		add(v.Child, v.ChildColumns, "virtual foreign key "+v.Name)
		add(v.Parent, v.ParentColumns, "referenced by virtual foreign key "+v.Name)
	}
	return out
}

func familyAllowed(types, family string) bool {
	if types == "" {
		return true
	}
	if ef := elemFamily(family); ef != "" {
		family = ef // name detectors also apply to arrays of that type
	}
	for _, t := range strings.Split(types, ",") {
		if strings.TrimSpace(t) == family {
			return true
		}
	}
	return false
}

func detectByName(ci *ColInfo, pol *MaskPolicy) {
	name := strings.ToLower(ci.Column)
	// A column like address_id or customer_id holds a reference, not the value itself.
	if name == "id" || strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_ids") {
		return
	}
	for _, d := range pol.NameDetectors {
		if d.re == nil || !d.re.MatchString(name) {
			continue
		}
		if d.tableRe != nil && !d.tableRe.MatchString(ci.rel()) {
			continue
		}
		if !familyAllowed(d.Types, ci.Family) {
			continue
		}
		ci.Category = d.Category
		ci.Reasons = append(ci.Reasons, "name looks like "+d.Category)
		return
	}
}

// SampleFamilies are the type families whose values are sampled for content detection.
func SampleFamilies(f string) bool { return f == "text" || f == "number" || f == "inet" || f == "json" }

// ApplySamples runs the content detectors on sampled values (values are not kept).
// In strict privacy mode (policy), hits below a detector's share but above the
// policy's floor (default 3 values and 1%) make a column "possibly" sensitive:
// it then needs a decision like any sensitive-looking column.
func ApplySamples(cols map[string]*ColInfo, samples map[string][]string, pol *MaskPolicy) {
	strict := pol != nil && pol.StrictPrivacy
	floor := pol.possiblyFloor()
	possible := func(share float64, n int) bool {
		return strict && n >= floor.MinValues && share >= floor.MinShare
	}
	for id, vals := range samples {
		ci := cols[id]
		if ci == nil {
			continue
		}
		ci.Sampled = true
		nonEmpty := 0
		for _, v := range vals {
			if strings.TrimSpace(v) != "" {
				nonEmpty++
			}
		}
		if nonEmpty == 0 {
			continue
		}
		if ci.Family == "json" {
			// JSON: documents with personal data in their values or under keys
			// that look like personal data (e.g. contact.email)
			if share, where, paths := jsonShare(vals, pol); share >= 0.3 {
				ci.Category = "json_pii"
				ci.JSONPaths = paths
				ci.Reasons = []string{fmt.Sprintf("%d%% of %s sampled documents hold personal data (%s)",
					int(math.Round(share*100)), fmtCount(int64(nonEmpty)), where)}
			} else if n := int(math.Round(share * float64(nonEmpty))); share > 0 && possible(share, n) && ci.Category == "" {
				ci.Category = "json_pii"
				ci.JSONPaths = paths
				ci.Reasons = []string{fmt.Sprintf("possibly json_pii: %s of %s sampled documents (%s) hold personal data (%s), below 30%%",
					fmtCount(int64(n)), fmtCount(int64(nonEmpty)), pctText(share), where)}
			}
			continue
		}
		bestShare, best := 0.0, ContentDetector{}
		lowShare, lowN, low := 0.0, 0, ContentDetector{} // the best hit below its detector's share
		for _, d := range pol.ContentDetectors {
			f := contentDetectors[d.Detector]
			if f == nil {
				continue
			}
			n := 0
			for _, v := range vals {
				if s := strings.TrimSpace(v); s != "" && f(s) {
					n++
				}
			}
			share := float64(n) / float64(nonEmpty)
			if share >= d.MinShare && share > bestShare {
				bestShare, best = share, d
			} else if share < d.MinShare && share > lowShare {
				lowShare, lowN, low = share, n, d
			}
		}
		if best.Detector == "" && low.Detector != "" && possible(lowShare, lowN) && ci.Category == "" {
			ci.Category = low.Category
			ci.Reasons = []string{fmt.Sprintf("possibly %s: %s of %s sampled values (%s) look like %s, below the policy's %s",
				low.Category, fmtCount(int64(lowN)), fmtCount(int64(nonEmpty)), pctText(lowShare), low.Detector, pctText(low.MinShare))}
			continue
		}
		if best.Detector == "" {
			// free text that contains emails, phone numbers or IBANs
			if ci.Family == "text" && (ci.Category == "" || ci.Category == "free_text") {
				if share, what := containsShare(vals); share >= 0.3 {
					ci.Category = "free_text"
					ci.Reasons = append(ci.Reasons, fmt.Sprintf("%d%% of %s sampled values contain %s",
						int(math.Round(share*100)), fmtCount(int64(nonEmpty)), what))
				} else if n := int(math.Round(share * float64(nonEmpty))); share > 0 && possible(share, n) && ci.Category == "" {
					ci.Category = "free_text"
					ci.Reasons = []string{fmt.Sprintf("possibly free_text: %s of %s sampled values (%s) contain %s, below 30%%",
						fmtCount(int64(n)), fmtCount(int64(nonEmpty)), pctText(share), what)}
				}
			}
			continue
		}
		reason := fmt.Sprintf("%d%% of %s sampled values look like %s", int(math.Round(bestShare*100)), fmtCount(int64(nonEmpty)), best.Detector)
		if ci.Category != "" && ci.Category != best.Category {
			reason += " (name suggested " + ci.Category + ")"
			ci.Reasons = nil
		}
		ci.Category = best.Category
		ci.Reasons = append(ci.Reasons, reason)
	}
}

// ---------------------------------------------------------------- inside text and JSON

var (
	reFindEmail = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	reFindPhone = regexp.MustCompile(`(\+31[ -]?|\b0)[1-9]([ -]?[0-9]){8}\b`)
	reFindIBAN  = regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}( ?[A-Z0-9]{4}){2,7}`)
)

// containsKinds names the kinds of personal data found inside a text.
func containsKinds(s string) []string {
	var out []string
	if reFindEmail.MatchString(s) {
		out = append(out, "email addresses")
	}
	if reFindPhone.MatchString(s) {
		out = append(out, "phone numbers")
	}
	if reFindIBAN.MatchString(s) {
		out = append(out, "IBANs")
	}
	return out
}

// containsShare: share of the non-empty values that contain personal data.
func containsShare(vals []string) (float64, string) {
	n, nonEmpty := 0, 0
	kinds := map[string]bool{}
	for _, v := range vals {
		if strings.TrimSpace(v) == "" {
			continue
		}
		nonEmpty++
		if k := containsKinds(v); len(k) > 0 {
			n++
			for _, x := range k {
				kinds[x] = true
			}
		}
	}
	if nonEmpty == 0 {
		return 0, ""
	}
	return float64(n) / float64(nonEmpty), joinKeys(kinds)
}

func joinKeys(m map[string]bool) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 4 {
		keys = append(keys[:4], "...")
	}
	return strings.Join(keys, ", ")
}

// jsonShare: share of the documents with personal data, and where it was found.
// The paths map holds each path with the category found there; a path inside an
// array is cut at the array (all strings below it get scrubbed).
func jsonShare(vals []string, pol *MaskPolicy) (float64, string, map[string]string) {
	n, docs := 0, 0
	where := map[string]bool{}
	paths := map[string]string{}
	for _, v := range vals {
		var doc any
		if json.Unmarshal([]byte(v), &doc) != nil {
			continue
		}
		docs++
		found := false
		var walk func(path, key string, x any)
		walk = func(path, key string, x any) {
			switch t := x.(type) {
			case map[string]any:
				for k, e := range t {
					walk(strings.TrimPrefix(path+"."+k, "."), k, e)
				}
			case []any:
				for _, e := range t {
					walk(path+"[]", key, e)
				}
			case string, float64:
				s := strings.TrimSpace(fmt.Sprint(t))
				if s == "" {
					return
				}
				cat := ""
				for _, d := range pol.ContentDetectors {
					if f := contentDetectors[d.Detector]; f != nil && f(s) && cat == "" {
						cat = d.Category
					}
				}
				if cat == "" && key != "" {
					probe := &ColInfo{Column: key, Family: "text"}
					detectByName(probe, pol)
					if probe.Category != "" && probe.Category != "free_text" {
						cat = probe.Category
					}
				}
				if cat == "" && len(containsKinds(s)) > 0 {
					cat = "free_text"
				}
				if cat != "" {
					found = true
					where[path] = true
					p := path
					if i := strings.Index(p, "[]"); i >= 0 {
						p, cat = strings.TrimSuffix(p[:i], "."), "free_text"
					}
					if p == "" {
						p, cat = ".", "free_text"
					}
					if old, ok := paths[p]; !ok || old == "free_text" {
						paths[p] = cat
					}
				}
			}
		}
		walk("", "", doc)
		if found {
			n++
		}
	}
	if docs == 0 {
		return 0, "", nil
	}
	return float64(n) / float64(docs), joinKeys(where), paths
}

// ---------------------------------------------------------------- content detectors

var contentDetectors = map[string]func(string) bool{
	"email":            isEmail,
	"iban":             isIBAN,
	"bsn":              isBSN,
	"phone_nl":         isPhoneNL,
	"postcode_nl":      isPostcodeNL,
	"ip":               isIP,
	"credit_card":      isCreditCard,
	"license_plate_nl": isLicensePlateNL,
	"phone_be":         isPhoneBE,
	"phone_de":         isPhoneDE,
	"phone_uk":         isPhoneUK,
	"postcode_uk":      isPostcodeUK,
	"national_id_be":   isNationalIDBE,
	"national_id_de":   isNationalIDDE,
	"national_id_uk":   isNationalIDUK,
	"license_plate_be": isLicensePlateBE,
	"license_plate_de": isLicensePlateDE,
	"license_plate_uk": isLicensePlateUK,
	"company_name":     isCompanyName,
}

func contentDetectorNames() []string {
	var out []string
	for n := range contentDetectors {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

var (
	reEmail      = regexp.MustCompile(`^[A-Za-z0-9._%+'-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)
	reIBAN       = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}$`)
	rePhoneNL    = regexp.MustCompile(`^(\+31|0031|0)[1-9][0-9]{8}$`)
	rePostcodeNL = regexp.MustCompile(`^[1-9][0-9]{3} ?[A-Za-z]{2}$`)
	// Dutch license plate side codes (without dashes)
	rePlateNL = regexp.MustCompile(`^([A-Z]{2}[0-9]{4}|[0-9]{4}[A-Z]{2}|[0-9]{2}[A-Z]{2}[0-9]{2}|[A-Z]{2}[0-9]{2}[A-Z]{2}|[A-Z]{4}[0-9]{2}|[0-9]{2}[A-Z]{4}|[0-9]{2}[A-Z]{3}[0-9]|[0-9][A-Z]{3}[0-9]{2}|[A-Z]{2}[0-9]{3}[A-Z]|[A-Z][0-9]{3}[A-Z]{2}|[A-Z]{3}[0-9]{2}[A-Z]|[0-9][A-Z]{2}[0-9]{3})$`)
)

func isEmail(s string) bool { return reEmail.MatchString(s) }

func onlyDigits(s string, keep string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if !strings.ContainsRune(keep, r) {
			return ""
		}
	}
	return b.String()
}

// isIBAN: format + mod-97 check.
func isIBAN(s string) bool {
	s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	if !reIBAN.MatchString(s) {
		return false
	}
	r := s[4:] + s[:4]
	mod := 0
	for _, c := range r {
		var v int
		switch {
		case c >= '0' && c <= '9':
			v = int(c - '0')
			mod = (mod*10 + v) % 97
		default:
			v = int(c-'A') + 10
			mod = (mod*100 + v) % 97
		}
	}
	return mod == 1
}

// isBSN: 9 digits (8 with a leading zero dropped) passing the 11-check.
func isBSN(s string) bool {
	d := onlyDigits(s, "")
	if len(d) == 8 {
		d = "0" + d
	}
	if len(d) != 9 || strings.Trim(d, "0") == "" {
		return false
	}
	sum := 0
	for i := 0; i < 8; i++ {
		sum += int(d[i]-'0') * (9 - i)
	}
	sum -= int(d[8] - '0')
	return sum%11 == 0
}

func isPhoneNL(s string) bool {
	r := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "")
	return rePhoneNL.MatchString(r.Replace(s))
}

func isPostcodeNL(s string) bool { return rePostcodeNL.MatchString(s) }

func isIP(s string) bool {
	if i := strings.IndexByte(s, '/'); i > 0 {
		s = s[:i]
	}
	return (strings.Contains(s, ".") || strings.Contains(s, ":")) && net.ParseIP(s) != nil
}

// isCreditCard: 13-19 digits passing the Luhn check (not all the same digit).
func isCreditCard(s string) bool {
	d := onlyDigits(s, " -")
	if len(d) < 13 || len(d) > 19 || strings.Count(d, d[:1]) == len(d) {
		return false
	}
	sum, alt := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if alt {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
		alt = !alt
	}
	return sum%10 == 0
}

func isLicensePlateNL(s string) bool {
	u := strings.ToUpper(strings.TrimSpace(s))
	p := strings.NewReplacer("-", "", " ", "").Replace(u)
	if len(p) != 6 || !rePlateNL.MatchString(p) {
		return false
	}
	if p == u {
		return true // written without separators: XX9999
	}
	// 1.5.1: with separators, a Dutch plate is three groups of letters or digits
	// (XX-99-99, 99-XXX-9, ...); "Nova 12" (a project name) is not one
	parts := strings.FieldsFunc(u, func(r rune) bool { return r == '-' || r == ' ' })
	if len(parts) != 3 {
		return false
	}
	for _, g := range parts {
		if g != strings.Map(keepLetters, g) && g != strings.Map(keepDigits, g) {
			return false
		}
	}
	return true
}

func keepLetters(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r
	}
	return -1
}

func keepDigits(r rune) rune {
	if r >= '0' && r <= '9' {
		return r
	}
	return -1
}

// SampleSQL reads up to limit rows of the given columns, as text.
// sampleTextChars: how much of a text value content detection reads.
const sampleTextChars = 4000

// The sample is spread over the whole table (1.5.0; before: the first rows as
// stored, so data only in newer rows could be missed): TABLESAMPLE takes about
// twice the limit at random, BERNOULLI (row by row) up to a million rows and
// SYSTEM (whole pages, without reading the rest) above that. A table of at most
// twice the limit, or without statistics, is read without a sample.
// textChars is how much of a text value is read (0 = sampleTextChars).
func SampleSQL(cat *Catalog, t *Table, cols []string, limit, textChars int) string {
	if textChars <= 0 {
		textChars = sampleTextChars
	}
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = quoteIdent(c) + "::text"
		if col := t.Column(c); col != nil && typeFamilyOf(col.Type) == "text" {
			// the detectors only need the start of a text: very large values
			// (documents, attachments stored as text) are not sent in full
			q[i] = fmt.Sprintf("left(%s::text, %d)", quoteIdent(c), textChars)
		}
	}
	only := "ONLY "
	if t.Partitioned {
		only = ""
	}
	sample := ""
	if t.RowsKnown && t.Rows > int64(2*limit) {
		pct := float64(2*limit) * 100 / float64(t.Rows)
		method := "BERNOULLI"
		if t.Rows > 1_000_000 {
			method = "SYSTEM"
		}
		sample = fmt.Sprintf(" TABLESAMPLE %s (%s)", method, strconv.FormatFloat(pct, 'f', -1, 64))
	}
	return fmt.Sprintf("SELECT %s FROM %s%s%s LIMIT %d", strings.Join(q, ", "), only, cat.Q(t.Name), sample, limit)
}

// ---------------------------------------------------------------- BE, DE, UK

var (
	rePhoneBE    = regexp.MustCompile(`^(\+32|0032|0)[1-9][0-9]{7,8}$`)
	rePhoneUK    = regexp.MustCompile(`^(\+44|0044|0)[1237][0-9]{8,9}$`)
	rePhoneDEInt = regexp.MustCompile(`^(\+49|0049)[1-9][0-9]{6,12}$`)
	// German numbers in national form need a separator after the area code
	// (0171 2345678, 030/1234567), so plain numbers starting with 0 do not count.
	rePhoneDE    = regexp.MustCompile(`^0[1-9][0-9]{1,4}[ /-][0-9][0-9 -]{3,10}[0-9]$`)
	rePostcodeUK = regexp.MustCompile(`^[A-Z]{1,2}[0-9][0-9A-Z]? ?[0-9][A-Z]{2}$`)
	reNINO       = regexp.MustCompile(`^[A-CEGHJ-PR-TW-Z][A-CEGHJ-NPR-TW-Z][0-9]{6}[A-D]$`)
	rePlateBE    = regexp.MustCompile(`^[0-9]-?[A-Z]{3}-?[0-9]{3}$`)
	rePlateDE    = regexp.MustCompile(`^[A-ZÄÖÜ]{1,3}[- ][A-Z]{1,2} ?[0-9]{1,4}[EH]?$`)
	rePlateUK    = regexp.MustCompile(`^[A-Z]{2}[0-9]{2} ?[A-Z]{3}$`)
)

func phoneDigits(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "", "/", "").Replace(s)
}

func isPhoneBE(s string) bool { return rePhoneBE.MatchString(phoneDigits(s)) }
func isPhoneUK(s string) bool { return rePhoneUK.MatchString(phoneDigits(s)) }
func isPhoneDE(s string) bool {
	return rePhoneDEInt.MatchString(phoneDigits(s)) || rePhoneDE.MatchString(strings.TrimSpace(s))
}

func isPostcodeUK(s string) bool {
	return rePostcodeUK.MatchString(strings.ToUpper(strings.TrimSpace(s)))
}

// isNationalIDBE: Belgian national register number, 11 digits (dots and dashes
// allowed), check = 97 - (first 9 digits mod 97), with 2 in front from 2000.
func isNationalIDBE(s string) bool {
	d := onlyDigits(s, ".- ")
	if len(d) != 11 {
		return false
	}
	// strconv, not fmt.Sscan: Sscan reads a leading 0 as octal (births 2000-2009, checks 08 and 09)
	p, _ := strconv.ParseInt(d[:9], 10, 64)
	c, _ := strconv.ParseInt(d[9:], 10, 64)
	return c == 97-p%97 || c == 97-(2000000000+p)%97
}

// isNationalIDDE: German tax ID, 11 digits, first not 0, in the first 10 one
// digit twice or three times and at least one digit missing, ISO 7064 check.
func isNationalIDDE(s string) bool {
	d := onlyDigits(s, " ")
	if len(d) != 11 || d[0] == '0' {
		return false
	}
	var cnt [10]int
	for i := 0; i < 10; i++ {
		cnt[d[i]-'0']++
	}
	multi, missing := 0, 0
	for _, n := range cnt {
		switch {
		case n == 0:
			missing++
		case n > 1:
			multi++
			if n > 3 {
				return false
			}
		}
	}
	if multi != 1 || missing == 0 {
		return false
	}
	return int(d[10]-'0') == steuerCheck(d[:10])
}

func steuerCheck(p string) int {
	prod := 10
	for i := 0; i < len(p); i++ {
		sum := (int(p[i]-'0') + prod) % 10
		if sum == 0 {
			sum = 10
		}
		prod = (sum * 2) % 11
	}
	if c := 11 - prod; c != 10 {
		return c
	}
	return 0
}

// isNationalIDUK: National Insurance number (AB123456C, spaces allowed).
func isNationalIDUK(s string) bool {
	n := strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	if !reNINO.MatchString(n) {
		return false
	}
	switch n[:2] {
	case "BG", "GB", "NK", "KN", "TN", "NT", "ZZ":
		return false
	}
	return true
}

func isLicensePlateBE(s string) bool {
	return rePlateBE.MatchString(strings.ToUpper(strings.TrimSpace(s)))
}
func isLicensePlateDE(s string) bool {
	return rePlateDE.MatchString(strings.ToUpper(strings.TrimSpace(s)))
}
func isLicensePlateUK(s string) bool {
	return rePlateUK.MatchString(strings.ToUpper(strings.TrimSpace(s)))
}

// ---------------------------------------------------------------- company names

// reLegalForm: a company name ends in a legal form or a typical company word.
var reLegalForm = regexp.MustCompile(`(?i)(^|[\s,])(b\.?v\.?|n\.?v\.?|v\.?o\.?f\.?|c\.?v\.?|bvba|vzw|asbl|srl|sprl|sa|sarl|sas|` +
	`gmbh|gmbh\s*&\s*co\.?\s*kg|ag|kg|ohg|ug|e\.\s?k\.|e\.\s?v\.|ltd\.?|limited|plc|llp|llc|inc\.?|corp\.?|` +
	`holding|holdings|groep|group|gruppe|groupe|&\s*(zonen|zn\.?|sons|s[oö]hne|fils|co\.?))$`)

// isCompanyName: a short value that ends in a legal form (Jansen B.V., Müller GmbH).
func isCompanyName(s string) bool {
	if len(s) > 100 || len(strings.Fields(s)) > 8 || len(strings.Fields(s)) < 2 {
		return false
	}
	return reLegalForm.MatchString(s)
}

// pctText writes a share as a percentage: "10%", "0.4%".
func pctText(share float64) string {
	p := share * 100
	if p >= 10 || p == math.Trunc(p) {
		return fmt.Sprintf("%.0f%%", p)
	}
	return strconv.FormatFloat(math.Round(p*10)/10, 'f', -1, 64) + "%"
}

// jsonSeenMax caps the paths kept per JSON column (jsonSeenPaths).
const jsonSeenMax = 500

// jsonSeenPaths (1.5.1) gives every object path ($.a, $.a.b, ...) in the sampled
// documents, sorted; array elements keep the path of the array, as in the JSON
// allowlist. More than jsonSeenMax paths: the list ends with "…" (then a path
// that is missing cannot be told from one that was cut off).
func jsonSeenPaths(vals []string) []string {
	seen := map[string]bool{}
	var walk func(path string, x any)
	walk = func(path string, x any) {
		switch t := x.(type) {
		case map[string]any:
			for k, e := range t {
				p := path + "." + k
				seen[p] = true
				walk(p, e)
			}
		case []any:
			for _, e := range t {
				walk(path, e)
			}
		}
	}
	for _, v := range vals {
		var doc any
		if json.Unmarshal([]byte(v), &doc) == nil {
			walk("$", doc)
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	if len(out) > jsonSeenMax {
		out = append(out[:jsonSeenMax], "…")
	}
	return out
}

// jsonUnseen (1.5.1) gives the paths of list that Detect did not see. checked is
// false when there is nothing to check against (no Detect since 1.5.1, or the
// list of seen paths was cut off).
func jsonUnseen(list, seen []string) (missing []string, checked bool) {
	if len(seen) == 0 || seen[len(seen)-1] == "…" {
		return nil, false
	}
	have := map[string]bool{"$": true}
	for _, p := range seen {
		have[p] = true
	}
	for _, p := range list {
		if n := normAllowPath(p); !have[n] {
			missing = append(missing, n)
		}
	}
	return missing, true
}

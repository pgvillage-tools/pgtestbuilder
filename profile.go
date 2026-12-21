package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const profileVersion = 1

// TableChoice is the user's decision for one table.
type TableChoice struct {
	Class   Class   `json:"class"`
	Percent float64 `json:"percent,omitempty"` // only for driving tables
}

// ColumnRule is the DBA's masking decision for one column (see docs/design/masking-design.md).
type ColumnRule struct {
	Method     string         `json:"method"`
	Options    map[string]any `json:"options,omitempty"`
	Locale     string         `json:"locale,omitempty"`
	LocaleFrom string         `json:"locale_from,omitempty"` // country column in the same row
	Reason     string         `json:"reason,omitempty"`      // for keep
}

// VirtualFK is a relationship the user defines (built in stage 2).
type VirtualFK struct {
	Name          string   `json:"name"`
	Child         string   `json:"child"`
	ChildColumns  []string `json:"child_columns"`
	Parent        string   `json:"parent"`
	ParentColumns []string `json:"parent_columns"`
	Condition     string   `json:"condition,omitempty"`
	Orphans       string   `json:"orphans"` // leave_out | copy | set_null
}

// Profile holds every choice for one source schema. It never contains passwords.
type Profile struct {
	Version     int                    `json:"version"`
	Source      ConnSettings           `json:"source"`
	Target      ConnSettings           `json:"target"`
	Seed        *uint64                `json:"seed,omitempty"`
	Tables      map[string]TableChoice `json:"tables"`
	VirtualFKs  []VirtualFK            `json:"virtual_fks"`
	DoNotFollow []string               `json:"do_not_follow"`
	Rejected    []string               `json:"rejected_suggestions"` // virtual FK suggestions the user rejected
	Policy      string                 `json:"policy,omitempty"`     // masking policy name (policies/<name>.json)
	Locale      string                 `json:"locale,omitempty"`     // fake data locale for this database ("" = policy)
	ColumnRules map[string]ColumnRule  `json:"column_rules"`         // masking rule per "table.column"

	// Content detection (Detect) results, kept so the tool remembers which columns
	// are sensitive by their content (e.g. JSON with emails) after a restart.
	DetectedAt *time.Time `json:"detected_at,omitempty"`
	// SavedBy and SavedAt (1.5.0, SEC-004): who saved the profile last, and when.
	SavedBy  string                  `json:"saved_by,omitempty"`
	SavedAt  *time.Time              `json:"saved_at,omitempty"`
	Detected map[string]DetectedInfo `json:"detected,omitempty"` // per "table.column"
	// DetectedColumns (1.5.0): every column and its type at the last Detect, so the
	// release check (strict privacy mode) sees columns added or changed since.
	DetectedColumns map[string]string `json:"detected_columns,omitempty"`
	// JSONSeen (1.5.1): per JSON column, every object path ($.a.b) seen in the
	// documents of the last Detect (no values), to check allowlist and paths.
	JSONSeen map[string][]string `json:"json_seen,omitempty"`
	// The masking policy the rules were last saved with: its fingerprint and what
	// it suggested per sensitive-looking column ("category:method"). On the next
	// load a changed policy is compared with this (see checkPolicyChange).
	PolicyFingerprint string            `json:"policy_fingerprint,omitempty"`
	PolicySuggestions map[string]string `json:"policy_suggestions,omitempty"`
}

// DetectedInfo is what content detection found for one column (no values).
type DetectedInfo struct {
	Category  string            `json:"category"`
	Reasons   []string          `json:"reasons"`
	JSONPaths map[string]string `json:"json_paths,omitempty"` // JSON: path → category found there
}

func NewProfile(src ConnSettings) *Profile {
	return &Profile{
		Version:     profileVersion,
		Source:      src,
		Tables:      map[string]TableChoice{},
		VirtualFKs:  []VirtualFK{},
		DoNotFollow: []string{},
		Rejected:    []string{},
		ColumnRules: map[string]ColumnRule{},
	}
}

// ProfileFileName gives one file per source database and schema (set),
// e.g. "localhost_5432_postgres_nibble.json" or
// "localhost_5432_postgres_nibent_core+fleet+hr.json".
func ProfileFileName(src ConnSettings) string {
	name := strings.Join([]string{src.Host, src.Port, src.Database, schemaSetName(src.SchemaList())}, "_")
	return safeFileName(name) + ".json"
}

// LoadProfile returns (nil, nil) when the file does not exist yet.
func LoadProfile(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if p.Version > profileVersion {
		return nil, fmt.Errorf("%s was made by a newer pgTestBuilder (profile version %d)", filepath.Base(path), p.Version)
	}
	if p.Tables == nil {
		p.Tables = map[string]TableChoice{}
	}
	if p.VirtualFKs == nil {
		p.VirtualFKs = []VirtualFK{}
	}
	if p.DoNotFollow == nil {
		p.DoNotFollow = []string{}
	}
	if p.Rejected == nil {
		p.Rejected = []string{}
	}
	if p.ColumnRules == nil {
		p.ColumnRules = map[string]ColumnRule{}
	}
	for i := range p.VirtualFKs {
		if p.VirtualFKs[i].Orphans == "" {
			p.VirtualFKs[i].Orphans = OrphansLeaveOut
		}
	}
	return &p, nil
}

// Save writes the profile via a temporary file, so a crash never leaves half a file.
func (p *Profile) Save(path string) error {
	p.Version = profileVersion
	now := time.Now()
	p.SavedBy, p.SavedAt = osUser(), &now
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

// ApplyTo merges the profile with the suggestions for the current catalog:
// tables in the profile keep the user's choice, new tables get the suggestion.
// It returns notes about tables that no longer exist or invalid entries.
func (p *Profile) ApplyTo(c *Catalog, sugg map[string]Suggestion) (map[string]*TableChoice, []string) {
	choices := SuggestedChoices(c, sugg)
	var notes []string
	names := make([]string, 0, len(p.Tables))
	for n := range p.Tables {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		tc := p.Tables[n]
		if _, ok := choices[n]; !ok {
			notes = append(notes, fmt.Sprintf("profile mentions table %q, which no longer exists", n))
			continue
		}
		if !validClass(tc.Class) {
			notes = append(notes, fmt.Sprintf("table %q: unknown class %q, using the suggestion", n, tc.Class))
			continue
		}
		if tc.Class == ClassDriving && (tc.Percent <= 0 || tc.Percent > 100) {
			notes = append(notes, fmt.Sprintf("table %q: percentage %v is not between 0 and 100, using %v", n, tc.Percent, defaultPercent))
			tc.Percent = defaultPercent
		}
		v := tc
		choices[n] = &v
	}
	for _, v := range p.VirtualFKs {
		if is := ValidateVirtualFK(c, v, nil, v.Name); is.HasError() {
			notes = append(notes, fmt.Sprintf("virtual FK %q no longer fits the schema: %s", v.Name, is[0].Msg))
		}
	}
	ruleIDs := make([]string, 0, len(p.ColumnRules))
	for id := range p.ColumnRules {
		ruleIDs = append(ruleIDs, id)
	}
	sort.Strings(ruleIDs)
	for _, id := range ruleIDs {
		r := p.ColumnRules[id]
		tn, cn := splitID(id)
		if t := c.Tables[tn]; t == nil || t.Column(cn) == nil {
			notes = append(notes, fmt.Sprintf("masking rule for %s: the column no longer exists", id))
		} else if methodByName(r.Method) == nil {
			notes = append(notes, fmt.Sprintf("masking rule for %s: unknown method %q", id, r.Method))
		}
	}
	realFK := map[string]bool{}
	for _, f := range c.FKs {
		realFK[f.Name] = true
	}
	for _, n := range p.DoNotFollow {
		if !realFK[n] {
			notes = append(notes, fmt.Sprintf("\"do not follow\" foreign key %q no longer exists", n))
		}
	}
	for _, n := range c.Names {
		if _, ok := p.Tables[n]; !ok && len(p.Tables) > 0 {
			notes = append(notes, fmt.Sprintf("new table %q: using the suggestion (%s)", n, sugg[n].Class.Label()))
		}
	}
	return choices, notes
}

const defaultPercent = 10.0

// SuggestedChoices turns the suggestions into choices.
func SuggestedChoices(c *Catalog, sugg map[string]Suggestion) map[string]*TableChoice {
	out := make(map[string]*TableChoice, len(c.Names))
	for _, n := range c.Names {
		out[n] = &TableChoice{Class: sugg[n].Class}
	}
	return out
}

// ParsePercent accepts "10", "12.5" and "12,5".
func ParsePercent(s string) (float64, error) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	if err != nil || v <= 0 || v > 100 {
		return 0, errors.New("a percentage between 0 and 100")
	}
	return v, nil
}

func fmtPercent(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// SavedText: "robert, 2026-12-18 12:01" ("" = not recorded, a profile from
// before 1.5.0).
func (p *Profile) SavedText() string {
	if p == nil || p.SavedBy == "" {
		return ""
	}
	if p.SavedAt == nil {
		return p.SavedBy
	}
	return p.SavedBy + ", " + p.SavedAt.Format("2006-01-02 15:04")
}

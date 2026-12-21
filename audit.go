package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
)

// MaskAudit is the masking report written for every Build (see docs/design/masking-design.md §8).
// It never contains the Build key or any data value.
type MaskAudit struct {
	Time              time.Time      `json:"time"`
	Source            string         `json:"source"`
	SourceServer      string         `json:"source_server"`                // product as version() reports it
	SourceIndexes     string         `json:"source_indexes"`               // temporary source indexes of this run ("none" or the list)
	NotValidFKs       string         `json:"not_valid_foreign_keys"`       // foreign keys to Structure only tables ("none" or the list)
	SourceIdentity    string         `json:"source_identity"`              // cluster and database of the source
	TargetIdentity    string         `json:"target_identity"`              // cluster and database of the target
	ExternalDropped   string         `json:"external_dropped"`             // objects in other schemas dropped with the target ("none" or who, why and which)
	ReleaseCheck      string         `json:"release_check"`                // "passed", or the problems and who built anyway, and why
	DiagnosticLog     string         `json:"diagnostic_log,omitempty"`     // 1.5.0: the diagnostic log file, when diagnostic logging was on
	ProfileSaved      string         `json:"profile_saved,omitempty"`      // 1.5.0: who saved the profile last, and when
	SourceConnection  string         `json:"source_connection,omitempty"`  // 1.5.0: sslmode, encryption, server identity verified
	DefinitionReview  []string       `json:"definition_review,omitempty"`  // 1.5.0 (BUG-003): copied definitions to review
	DefinitionChanges []string       `json:"definition_changes,omitempty"` // 1.5.1: definitions pgTestBuilder changed
	Logins            string         `json:"logins,omitempty"`             // 1.5.0: the logins, and whether a superuser was used
	TargetConnection  string         `json:"target_connection,omitempty"`
	SourceSchema      string         `json:"source_schema"`
	Target            string         `json:"target"`
	TargetSchema      string         `json:"target_schema"`
	Seed              uint64         `json:"seed"`
	Policy            string         `json:"policy"`
	PolicyFingerprint string         `json:"policy_fingerprint"`
	PolicyStatus      string         `json:"policy_status,omitempty"` // the policy against the profile's rules
	Locale            string         `json:"locale"`
	Locales           string         `json:"locales"` // where the word lists and formats came from
	OSUser            string         `json:"os_user"` // who ran the Build (operating-system user)
	BuildKey          string         `json:"build_key"`
	DetectedAt        *time.Time     `json:"detected_at"` // last content detection (nil = never)
	Counts            map[string]int `json:"counts"`

	Tables     []AuditTable    `json:"tables"`      // class and copied rows of every table
	VirtualFKs []VirtualFK     `json:"virtual_fks"` // used by the selection
	Methods    []AuditMethod   `json:"methods"`     // masked columns and rows per method
	KeyGroups  []AuditKeyGroup `json:"key_groups"`  // key columns masked together
	Columns    []*MaskColumn   `json:"columns"`
	Timing     *AuditTiming    `json:"timing,omitempty"`

	Notes []string `json:"-"` // set by Write: what the PDF left out (for the log)
}

// AuditTiming is where the time of the Build went.
type AuditTiming struct {
	Total           time.Duration `json:"total_ns"`
	Selection       time.Duration `json:"selection_ns"`
	SelectionPhases []PhaseTime   `json:"selection_phases"`
	BuildPhases     []PhaseTime   `json:"build_phases"`
	Copies          []CopyTime    `json:"copies"`          // per table, slowest first
	SelectionSteps  []StepTime    `json:"selection_steps"` // slowest, at most 15
	BuildSteps      []StepTime    `json:"build_steps"`     // slowest keys / indexes / FKs, at most 15
}

const auditTopSteps = 15

func topSteps(list []StepTime) []StepTime {
	out := append([]StepTime(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].D > out[j].D })
	if len(out) > auditTopSteps {
		out = out[:auditTopSteps]
	}
	return out
}

// AuditTable is one table of the Build.
type AuditTable struct {
	Name    string  `json:"name"`
	Class   Class   `json:"class"`
	Percent float64 `json:"percent,omitempty"`
	Rows    int64   `json:"rows"` // copied
}

// AuditMethod sums up one masking method.
type AuditMethod struct {
	Method  string `json:"method"`
	Columns int    `json:"columns"`
	Rows    int64  `json:"rows"`
}

// AuditKeyGroup is a key column with a key method and the columns that follow it.
type AuditKeyGroup struct {
	Leader    string         `json:"leader"`
	Method    string         `json:"method"`
	Effective map[string]any `json:"effective_options,omitempty"`
	Members   []string       `json:"members"` // the other columns of the group
}

// AuditContext is what the report needs to know about the Build besides masking.
type AuditContext struct {
	Tables                         []string                // all tables, in order
	Choices                        map[string]*TableChoice // class per table
	VirtualFKs                     []VirtualFK
	DetectedAt                     *time.Time
	PolicyStatus                   string        // see appUI.policyStatus
	SourceServer                   string        // ServerInfo.Product of the source
	SourceIndexes                  string        // SourceIndexAudit of the indexes created for this run
	NotValidFKs                    string        // NotValidAudit of the Build
	SourceIdentity, TargetIdentity string        // ServerInfo.IdentityText of source and target
	ExternalDropped                string        // BuildGuard.DropAudit
	ReleaseCheck                   string        // ReleaseCheck.Audit
	DiagnosticLog                  string        // the diagnostic log file ("" = off)
	ProfileSaved                   string        // Profile.SavedText
	SourceConnection               string        // ConnSecurity.Text of the source
	TargetConnection               string        // ConnSecurity.Text of the target
	Logins                         string        // loginsAudit
	Total                          time.Duration // whole Build (0 = unknown)
	Report                         *BuildReport  // phases, steps and copies of the Build (nil = no timing)
}

// localeSummary: every locale with where it came from (file with its
// fingerprint, or built in), e.g. "NL file 3fa2c1, DE built-in, UK file 9b0e44".
func localeSummary(set *LocaleSet) string {
	var parts []string
	for _, c := range set.Codes() {
		l := set.Get(c)
		switch {
		case l == nil:
			continue
		case l.Source == "built-in":
			parts = append(parts, c+" built-in")
		default:
			parts = append(parts, c+" file "+l.Fingerprint)
		}
	}
	return strings.Join(parts, ", ")
}

func NewMaskAudit(m *Masker, src, tgt ConnSettings, seed uint64, pol *MaskPolicy, locale string, res *SelectionResult, ctx AuditContext) *MaskAudit {
	a := &MaskAudit{
		Time: time.Now(), Source: src.String(), SourceSchema: src.Schema, Target: tgt.String(), TargetSchema: tgt.Schema,
		Seed: seed, PolicyFingerprint: policyFingerprint(pol), Locale: locale,
		BuildKey: "random, for this Build only; not stored", OSUser: osUser(),
		DetectedAt: ctx.DetectedAt, PolicyStatus: ctx.PolicyStatus, SourceServer: ctx.SourceServer,
		SourceIndexes: ctx.SourceIndexes, NotValidFKs: ctx.NotValidFKs,
		SourceIdentity: ctx.SourceIdentity, TargetIdentity: ctx.TargetIdentity, ExternalDropped: ctx.ExternalDropped,
		ReleaseCheck: ctx.ReleaseCheck, DiagnosticLog: ctx.DiagnosticLog, ProfileSaved: ctx.ProfileSaved,
		SourceConnection: ctx.SourceConnection, TargetConnection: ctx.TargetConnection, Logins: ctx.Logins,
		Counts: m.Counts(), Columns: m.Columns,
		VirtualFKs: append([]VirtualFK{}, ctx.VirtualFKs...),
	}
	if pol != nil {
		a.Policy = pol.Name
		a.Locales = localeSummary(pol.Locales)
	}
	rows := func(table string) int64 {
		if res != nil {
			if t := res.Tables[table]; t != nil {
				return t.Selected()
			}
		}
		return 0
	}
	for _, c := range a.Columns {
		c.Rows = rows(c.Table)
	}
	for _, t := range ctx.Tables {
		at := AuditTable{Name: t, Rows: rows(t)}
		if ch := ctx.Choices[t]; ch != nil {
			at.Class = ch.Class
			if ch.Class == ClassDriving {
				at.Percent = ch.Percent
			}
		}
		a.Tables = append(a.Tables, at)
	}
	// per method
	byMethod := map[string]*AuditMethod{}
	for _, c := range a.Columns {
		if c.Status != MaskMasked {
			continue
		}
		am := byMethod[c.Method]
		if am == nil {
			am = &AuditMethod{Method: c.Method}
			byMethod[c.Method] = am
		}
		am.Columns++
		am.Rows += c.Rows
	}
	for _, am := range byMethod {
		a.Methods = append(a.Methods, *am)
	}
	sort.Slice(a.Methods, func(i, j int) bool { return a.Methods[i].Method < a.Methods[j].Method })
	// key groups: a leader with the other columns of its group
	groups := map[string]*AuditKeyGroup{}
	for _, c := range a.Columns {
		if c.Status != MaskMasked || c.KeyGroup == "" {
			continue
		}
		g := groups[c.KeyGroup]
		if g == nil {
			g = &AuditKeyGroup{Leader: c.KeyGroup}
			groups[c.KeyGroup] = g
		}
		if c.ID() == c.KeyGroup {
			g.Method, g.Effective = c.Method, c.Effective
		} else {
			g.Members = append(g.Members, c.ID())
		}
	}
	for _, g := range groups {
		a.KeyGroups = append(a.KeyGroups, *g)
	}
	sort.Slice(a.KeyGroups, func(i, j int) bool { return a.KeyGroups[i].Leader < a.KeyGroups[j].Leader })
	if ctx.Report != nil {
		a.DefinitionReview = append([]string(nil), ctx.Report.Review...)
		a.DefinitionChanges = append([]string(nil), ctx.Report.Rewrites...)
	}
	if ctx.Report != nil && res != nil {
		t := &AuditTiming{Total: ctx.Total, Selection: res.Duration, SelectionPhases: res.Phases, BuildPhases: ctx.Report.Phases,
			SelectionSteps: topSteps(res.Steps), BuildSteps: topSteps(ctx.Report.Steps)}
		t.Copies = append(t.Copies, ctx.Report.Copies...)
		sort.SliceStable(t.Copies, func(i, j int) bool { return t.Copies[i].D > t.Copies[j].D })
		a.Timing = t
	}
	return a
}

// timingRows gives the rows of the time breakdown tables (shared by text and Markdown).
func (a *MaskAudit) timingRows() (parts, selPhases, copies, selSteps, buildSteps [][]string) {
	t := a.Timing
	dur := func(d time.Duration) string {
		if d < time.Second {
			return d.Round(time.Millisecond).String()
		}
		return d.Round(100 * time.Millisecond).String()
	}
	share := func(d time.Duration) string {
		if t.Total <= 0 {
			return "-"
		}
		return fmt.Sprintf("%.0f%%", 100*d.Seconds()/t.Total.Seconds())
	}
	var sum time.Duration
	parts = append(parts, []string{"selection", dur(t.Selection), share(t.Selection)})
	sum += t.Selection
	for _, p := range t.BuildPhases {
		parts = append(parts, []string{p.Name, dur(p.D), share(p.D)})
		sum += p.D
	}
	if t.Total > sum {
		parts = append(parts, []string{"other (connecting, checks, commit)", dur(t.Total - sum), share(t.Total - sum)})
	}
	parts = append(parts, []string{"**total**", dur(t.Total), "100%"})
	for _, p := range t.SelectionPhases {
		selPhases = append(selPhases, []string{p.Name, dur(p.D), share(p.D)})
	}
	masked := map[string]int{}
	for _, c := range a.Columns {
		if c.Status == MaskMasked {
			masked[c.Table]++
		}
	}
	for _, c := range t.Copies {
		rate := "-"
		if c.D > 0 && c.Rows > 0 {
			rate = fmtCount(int64(float64(c.Rows) / c.D.Seconds()))
		}
		copies = append(copies, []string{c.Table, fmtCount(c.Rows), dur(c.D), rate, fmt.Sprint(masked[c.Table])})
	}
	for _, s := range t.SelectionSteps {
		selSteps = append(selSteps, []string{s.Step, dur(s.D), fmtCount(s.Rows)})
	}
	for _, s := range t.BuildSteps {
		buildSteps = append(buildSteps, []string{s.Step, dur(s.D)})
	}
	return
}

// Write stores the report as text, Markdown and JSON in dir; it returns the text file.
func (a *MaskAudit) Write(dir string) (string, error) {
	if err := mkdirData(dir); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return "", err
	}
	b = []byte(redactValues(string(b))) // never data values in the report (DATA-003)
	// the .json claims the name: two Builds in the same second get their own report
	name, err := safeJoin(dir, fmt.Sprintf("%s_%s", schemaSetName(splitSchemas(a.TargetSchema)), a.Time.Format("20060102_150405")))
	if err != nil {
		return "", err
	}
	f, base, err := createUnique(name, ".json", dataFilePerm(), ".txt", ".md", ".pdf")
	if err != nil {
		return "", err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	installed := installAuditDefaults(dir) // the package's logo and template, the first time
	md := a.Markdown()
	if tpl, err := os.ReadFile(filepath.Join(dir, "template.md")); err == nil {
		md = a.MarkdownFrom(string(tpl))
	}
	md = redactValues(md)
	if err := writeDataFile(base+".md", []byte(md)); err != nil {
		return "", err
	}
	pdf, notes := markdownPDF(md, dir, a.Time)
	a.Notes = append(installed, notes...)
	if err := writeDataFile(base+".pdf", pdf); err != nil {
		return "", err
	}
	return base + ".txt", writeDataFile(base+".txt", []byte(redactValues(a.Text())))
}

func (a *MaskAudit) Text() string {
	var b strings.Builder
	rowsOf := map[string]int64{}
	for _, t := range a.Tables {
		rowsOf[t.Name] = t.Rows
	}
	fmt.Fprintf(&b, "pgTestBuilder %s masking audit\n\n", version)
	fmt.Fprintf(&b, "Build:      %s\n", a.Time.Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(&b, "Source:     %s %s %s\n", a.Source, schemaWord(a.SourceSchema), a.SourceSchema)
	if a.SourceServer != "" {
		fmt.Fprintf(&b, "            %s\n", a.SourceServer)
	}
	if a.SourceIdentity != "" {
		fmt.Fprintf(&b, "            %s\n", a.SourceIdentity)
	}
	if a.SourceIndexes != "" {
		fmt.Fprintf(&b, "Temporary source indexes: %s\n", a.SourceIndexes)
	}
	if a.NotValidFKs != "" && a.NotValidFKs != "none" {
		fmt.Fprintf(&b, "Foreign keys NOT VALID: %s\n", a.NotValidFKs)
	}
	fmt.Fprintf(&b, "Target:     %s %s %s\n", a.Target, schemaWord(a.TargetSchema), a.TargetSchema)
	if a.TargetIdentity != "" {
		fmt.Fprintf(&b, "            %s\n", a.TargetIdentity)
	}
	if a.ExternalDropped != "" && a.ExternalDropped != "none" {
		fmt.Fprintf(&b, "Objects in other schemas dropped: %s\n", a.ExternalDropped)
	}
	if a.ReleaseCheck != "" {
		fmt.Fprintf(&b, "Release check: %s\n", a.ReleaseCheck)
	}
	if a.SourceConnection != "" {
		fmt.Fprintf(&b, "Source connection: %s\n", a.SourceConnection)
	}
	if a.TargetConnection != "" {
		fmt.Fprintf(&b, "Target connection: %s\n", a.TargetConnection)
	}
	if a.Logins != "" {
		fmt.Fprintf(&b, "Logins: %s\n", a.Logins)
	}
	if a.ProfileSaved != "" {
		fmt.Fprintf(&b, "Profile saved: %s\n", a.ProfileSaved)
	}
	if a.DiagnosticLog != "" {
		fmt.Fprintf(&b, "Diagnostic logging was on: %s\n", a.DiagnosticLog)
	}
	fmt.Fprintf(&b, "Seed:       %d\n", a.Seed)
	fmt.Fprintf(&b, "Run by:     %s (operating-system user)\n", dash(a.OSUser))
	fmt.Fprintf(&b, "Policy:     %s (fingerprint %s), locale %s\n", a.Policy, a.PolicyFingerprint, a.Locale)
	if a.PolicyStatus != "" {
		fmt.Fprintf(&b, "            %s\n", a.PolicyStatus)
	}
	if a.Locales != "" {
		fmt.Fprintf(&b, "Locales:    %s\n", a.Locales)
	}
	fmt.Fprintf(&b, "Build key:  %s\n", a.BuildKey)
	if a.DetectedAt != nil {
		fmt.Fprintf(&b, "Detect:     content detection last run %s, saved in the profile (not run during this Build)\n", a.DetectedAt.Format("2006-01-02 15:04"))
	} else {
		fmt.Fprintf(&b, "Detect:     content detection NEVER run for this source: columns only recognisable by\n"+
			"            their content may be missing below\n")
	}
	empty := 0
	for _, c := range a.Columns {
		if c.Status == MaskMasked && c.Rows == 0 {
			empty++
		}
	}
	fmt.Fprintf(&b, "Summary:    %d masked (%d of them only partially, %d in tables with no copied rows), %d kept, %d not sensitive, %d NOT masked (no rule or not applied)\n",
		a.Counts[MaskMasked], a.partialCount(), empty, a.Counts[MaskKept], a.Counts[MaskNotSensitive], a.Counts[MaskNoRule]+a.Counts[MaskNotApplied])

	table := func(header string, lines []string) {
		tw := tabwriter.NewWriter(&b, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  "+header)
		for _, l := range lines {
			fmt.Fprintln(tw, "  "+l)
		}
		tw.Flush()
	}
	rowsText := func(rows [][]string) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = strings.ReplaceAll(strings.Join(r, "\t"), "**", "")
		}
		return out
	}

	// ---- time breakdown
	if a.Timing != nil {
		parts, selPhases, copies, selSteps, buildSteps := a.timingRows()
		fmt.Fprintf(&b, "\nTime breakdown\n")
		table("part\ttime\tshare", rowsText(parts))
		fmt.Fprintf(&b, "\nSelection phases\n")
		table("phase\ttime\tshare", rowsText(selPhases))
		fmt.Fprintf(&b, "\nData copy per table (slowest first)\n")
		table("table\trows\ttime\trows/s\tmasked columns", rowsText(copies))
		fmt.Fprintf(&b, "\nSlowest selection steps (%d)\n", len(selSteps))
		if len(selSteps) > 0 {
			table("step\ttime\tnew rows", rowsText(selSteps))
		}
		fmt.Fprintf(&b, "\nSlowest keys, indexes and other structure steps (%d)\n", len(buildSteps))
		if len(buildSteps) > 0 {
			table("step\ttime", rowsText(buildSteps))
		}
	}

	// ---- Build context
	fmt.Fprintf(&b, "\nTables (%d): class and rows copied\n", len(a.Tables))
	var tl []string
	for _, t := range a.Tables {
		cls := string(t.Class)
		if t.Class == ClassParent {
			cls = "parent only"
		}
		if t.Class == ClassStructure {
			cls = "structure only (no rows)"
		}
		if t.Class == ClassDriving {
			cls = fmt.Sprintf("driving %g%%", t.Percent)
		}
		tl = append(tl, fmt.Sprintf("%s\t%s\t%s", t.Name, dash(cls), fmtCount(t.Rows)))
	}
	table("table\tclass\trows", tl)
	fmt.Fprintf(&b, "\nVirtual foreign keys (%d)\n", len(a.VirtualFKs))
	for _, v := range a.VirtualFKs {
		cond := ""
		if strings.TrimSpace(v.Condition) != "" {
			cond = ", when " + v.Condition
		}
		fmt.Fprintf(&b, "  %s: %s(%s) → %s(%s), orphans: %s%s\n", v.Name, v.Child, strings.Join(v.ChildColumns, ", "),
			v.Parent, strings.Join(v.ParentColumns, ", "), orphanLabel(v.Orphans), cond)
	}

	// ---- per method
	fmt.Fprintf(&b, "\nMasking per method (%d)\n", len(a.Methods))
	if len(a.Methods) > 0 {
		var ml []string
		for _, m := range a.Methods {
			ml = append(ml, fmt.Sprintf("%s\t%d\t%s", m.Method, m.Columns, fmtCount(m.Rows)))
		}
		table("method\tcolumns\trows", ml)
	}

	// ---- masked columns (tables with copied rows)
	var masked, emptyCols []*MaskColumn
	for _, c := range a.Columns {
		if c.Status != MaskMasked {
			continue
		}
		if c.Rows == 0 {
			emptyCols = append(emptyCols, c)
		} else {
			masked = append(masked, c)
		}
	}
	fmt.Fprintf(&b, "\nMasked columns (%d)\n", len(masked))
	if len(masked) > 0 {
		var cl []string
		for _, c := range masked {
			note := c.Note
			if c.Via != "" {
				note = strings.TrimSuffix("follows "+c.Via+"; "+note, "; ")
			}
			cl = append(cl, fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s", c.ID(), c.Method, dash(c.Locale), fmtEffective(c.Effective), fmtCount(c.Rows), note))
		}
		table("column\tmethod\tlocale\toptions\trows\tnote", cl)
	}

	// JSON paths, one per line
	for _, c := range append(append([]*MaskColumn{}, masked...), emptyCols...) {
		if p, ok := c.Effective["paths"].(map[string]any); ok {
			fmt.Fprintf(&b, "\nJSON paths of %s\n", c.ID())
			keys := make([]string, 0, len(p))
			for k := range p {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "  %s → %v\n", k, p[k])
			}
		}
	}

	// ---- key groups
	fmt.Fprintf(&b, "\nKey groups (%d): references between these columns stay consistent\n", len(a.KeyGroups))
	for _, g := range a.KeyGroups {
		fmt.Fprintf(&b, "  %s  %s (%s), %s rows\n", g.Leader, g.Method, fmtEffective(g.Effective), fmtCount(rowsOf[tableOfID(g.Leader)]))
		for _, mbr := range g.Members {
			fmt.Fprintf(&b, "    ← %s, %s rows\n", mbr, fmtCount(rowsOf[tableOfID(mbr)]))
		}
	}

	// ---- rule set, nothing copied
	fmt.Fprintf(&b, "\nRule set, no rows copied (%d): the table is empty in this Build\n", len(emptyCols))
	if len(emptyCols) > 0 {
		var el []string
		for _, c := range emptyCols {
			el = append(el, fmt.Sprintf("%s\t%s\t%s", c.ID(), c.Method, fmtEffective(c.Effective)))
		}
		table("column\tmethod\toptions", el)
	}

	// ---- not masked
	section := func(title string, statuses []string, header string, line func(c *MaskColumn) string) {
		var list []string
		for _, c := range a.Columns {
			if contains(statuses, c.Status) {
				list = append(list, line(c))
			}
		}
		fmt.Fprintf(&b, "\n%s (%d)\n", title, len(list))
		if len(list) > 0 {
			table(header, list)
		}
	}
	section("Sensitive-looking, NOT masked", []string{MaskNoRule, MaskNotApplied}, "column\tcategory\trule\trows\treason", func(c *MaskColumn) string {
		return fmt.Sprintf("%s\t%s\t%s\t%s\t%s", c.ID(), dash(c.Category), dash(c.Method), fmtCount(c.Rows), c.Note)
	})
	section("Kept by the DBA", []string{MaskKept}, "column\tcategory\trows\treason", func(c *MaskColumn) string {
		return fmt.Sprintf("%s\t%s\t%s\t%s", c.ID(), dash(c.Category), fmtCount(c.Rows), dash(c.Note))
	})
	section("Marked not sensitive by the DBA", []string{MaskNotSensitive}, "column\tdetected as", func(c *MaskColumn) string {
		return fmt.Sprintf("%s\t%s", c.ID(), dash(c.Category))
	})
	if len(a.DefinitionReview) > 0 {
		fmt.Fprintf(&b, "\nDefinitions to review (%d):\n", len(a.DefinitionReview))
		for _, r := range a.DefinitionReview {
			fmt.Fprintf(&b, "  %s\n", r)
		}
	}
	if len(a.DefinitionChanges) > 0 {
		fmt.Fprintf(&b, "\nChanged by pgTestBuilder (%d):\n", len(a.DefinitionChanges))
		for _, r := range a.DefinitionChanges {
			fmt.Fprintf(&b, "  %s\n", r)
		}
	}
	return b.String()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// fmtEffective shows options as "key: value, ..." (JSON paths as a count;
// they are listed separately).
func fmtEffective(o map[string]any) string {
	if len(o) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := o[k]
		if p, ok := v.(map[string]any); ok && k == "paths" {
			parts = append(parts, fmt.Sprintf("%d paths (see below)", len(p)))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s: %v", k, v))
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------- Markdown

// mdCell makes a value safe for a Markdown table cell.
func tableOfID(id string) string { t, _ := splitID(id); return t }

// schemaWord is "schema" or "schemas" for a (comma separated) schema list.
func schemaWord(list string) string {
	if len(splitSchemas(list)) > 1 {
		return "schemas"
	}
	return "schema"
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

func mdTable(b *strings.Builder, header []string, rows [][]string) {
	fmt.Fprintf(b, "| %s |\n|", strings.Join(header, " | "))
	for range header {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	for _, r := range rows {
		c := make([]string, len(r))
		for i, v := range r {
			c[i] = mdCell(v)
		}
		fmt.Fprintf(b, "| %s |\n", strings.Join(c, " | "))
	}
}

// Markdown gives the same report as Text, as a Markdown document.
// mdSections builds the Markdown report as named sections, in the default
// order. Markdown() joins them; a template (audit/template.md) places them.
func (a *MaskAudit) mdSections() (order []string, secs map[string]string, fields map[string]string) {
	secs = map[string]string{}
	var b *strings.Builder
	var cur string
	start := func(name string) {
		if b != nil {
			secs[cur] = b.String()
		}
		cur, b = name, &strings.Builder{}
		order = append(order, name)
	}
	start("title")
	rowsOf := map[string]int64{}
	var copied int64
	for _, t := range a.Tables {
		rowsOf[t.Name] = t.Rows
		copied += t.Rows
	}
	fmt.Fprintf(b, "# Masking audit: %s\n\n", a.TargetSchema)
	detect := "**never run** for this source: columns only recognisable by their content may be missing"
	if a.DetectedAt != nil {
		detect = "last run " + a.DetectedAt.Format("2006-01-02 15:04") + ", saved in the profile (not run during this Build)"
	}
	empty := 0
	for _, c := range a.Columns {
		if c.Status == MaskMasked && c.Rows == 0 {
			empty++
		}
	}
	start("info")
	mdTable(b, []string{"", ""}, [][]string{
		{"Build", a.Time.Format("2006-01-02 15:04:05 MST")},
		{"Source", a.Source + " " + schemaWord(a.SourceSchema) + " `" + a.SourceSchema + "`"},
		{"Source server", dash(a.SourceServer)},
		{"Source identity", dash(a.SourceIdentity)},
		{"Source connection", dash(a.SourceConnection)},
		{"Temporary source indexes", dash(a.SourceIndexes)},
		{"Foreign keys NOT VALID", dash(a.NotValidFKs)},
		{"Target", a.Target + " " + schemaWord(a.TargetSchema) + " `" + a.TargetSchema + "`"},
		{"Target identity", dash(a.TargetIdentity)},
		{"Target connection", dash(a.TargetConnection)},
		{"Objects in other schemas dropped", dash(a.ExternalDropped)},
		{"Release check", dash(a.ReleaseCheck)},
		{"Profile saved", dash(a.ProfileSaved)},
		{"Diagnostic logging", diagText(a.DiagnosticLog)},
		{"Seed", fmt.Sprint(a.Seed)},
		{"Run by", dash(a.OSUser) + " (operating-system user)"},
		{"Logins", dash(a.Logins)},
		{"Rows copied", fmtCount(copied)},
		{"Policy", fmt.Sprintf("%s (fingerprint %s), locale %s%s", a.Policy, a.PolicyFingerprint, a.Locale, policyNote(a.PolicyStatus))},
		{"Locales", dash(a.Locales)},
		{"Build key", a.BuildKey},
		{"Content detection", detect},
	})
	start("summary")
	fmt.Fprintf(b, "\n**Summary:** %d columns masked (%d of them **only partially**, %d in tables with no copied rows), %d kept, %d not sensitive, **%d NOT masked**.\n",
		a.Counts[MaskMasked], a.partialCount(), empty, a.Counts[MaskKept], a.Counts[MaskNotSensitive], a.Counts[MaskNoRule]+a.Counts[MaskNotApplied])

	// time breakdown
	start("time_breakdown")
	if a.Timing != nil {
		parts, selPhases, copies, selSteps, buildSteps := a.timingRows()
		fmt.Fprintf(b, "\n## Time breakdown\n\n")
		mdTable(b, []string{"Part", "Time", "Share"}, parts)
		fmt.Fprintf(b, "\n### Selection phases\n\n")
		mdTable(b, []string{"Phase", "Time", "Share of total"}, selPhases)
		fmt.Fprintf(b, "\n### Data copy per table (slowest first)\n\n")
		mdTable(b, []string{"Table", "Rows", "Time", "Rows/s", "Masked columns"}, copies)
		fmt.Fprintf(b, "\n### Slowest selection steps\n\n")
		if len(selSteps) == 0 {
			b.WriteString("None of 1 second or more.\n")
		} else {
			mdTable(b, []string{"Step", "Time", "New rows"}, selSteps)
			n := 0
			for _, st := range a.Timing.SelectionSteps {
				if st.Plan != "" {
					n++
				}
			}
			if n > 0 {
				b.WriteString("\nQuery plans of these steps, as PostgreSQL chose them just before the step ran (EXPLAIN, not executed; " +
					"on smaller tables the plan is only asked for after a slow step, and then says so):\n")
				for _, st := range a.Timing.SelectionSteps {
					if st.Plan == "" {
						continue
					}
					fmt.Fprintf(b, "\n<details><summary>%s (%s)</summary>\n\n```text\n%s\n```\n\n</details>\n",
						mdCell(st.Step), st.D.Round(100*time.Millisecond), strings.TrimRight(st.Plan, "\n"))
				}
			}
		}
		fmt.Fprintf(b, "\n### Slowest keys, indexes and other structure steps\n\n")
		if len(buildSteps) == 0 {
			b.WriteString("None of 1 second or more.\n")
		} else {
			mdTable(b, []string{"Step", "Time"}, buildSteps)
		}
	}

	// masking per method
	start("masking_per_method")
	fmt.Fprintf(b, "\n## Masking per method\n\n")
	var mr [][]string
	for _, m := range a.Methods {
		mr = append(mr, []string{"`" + m.Method + "`", fmt.Sprint(m.Columns), fmtCount(m.Rows)})
	}
	if len(mr) == 0 {
		b.WriteString("No masked columns.\n")
	} else {
		mdTable(b, []string{"Method", "Columns", "Rows"}, mr)
	}

	var masked, emptyCols []*MaskColumn
	for _, c := range a.Columns {
		if c.Status != MaskMasked {
			continue
		}
		if c.Rows == 0 {
			emptyCols = append(emptyCols, c)
		} else {
			masked = append(masked, c)
		}
	}
	start("masked_columns")
	fmt.Fprintf(b, "\n## Masked columns (%d)\n\n", len(masked))
	var cr [][]string
	for _, c := range masked {
		note := c.Note
		if c.Via != "" {
			note = strings.TrimSuffix("follows `"+c.Via+"`; "+note, "; ")
		}
		cr = append(cr, []string{"`" + c.ID() + "`", "`" + c.Method + "`", dash(c.Locale), fmtEffective(c.Effective), fmtCount(c.Rows), note})
	}
	if len(cr) > 0 {
		mdTable(b, []string{"Column", "Method", "Locale", "Options", "Rows", "Note"}, cr)
	}
	for _, c := range append(append([]*MaskColumn{}, masked...), emptyCols...) {
		if p, ok := c.Effective["paths"].(map[string]any); ok {
			fmt.Fprintf(b, "\nJSON paths of `%s`:\n\n", c.ID())
			keys := make([]string, 0, len(p))
			for k := range p {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(b, "- `%s` → `%v`\n", k, p[k])
			}
		}
	}

	start("key_groups")
	fmt.Fprintf(b, "\n## Key groups (%d)\n\nReferences between the columns of a group stay consistent.\n", len(a.KeyGroups))
	for _, g := range a.KeyGroups {
		fmt.Fprintf(b, "\n- **`%s`**: `%s` (%s), %s rows\n", g.Leader, g.Method, fmtEffective(g.Effective), fmtCount(rowsOf[tableOfID(g.Leader)]))
		for _, mbr := range g.Members {
			fmt.Fprintf(b, "  - ← `%s`, %s rows\n", mbr, fmtCount(rowsOf[tableOfID(mbr)]))
		}
	}

	start("rule_no_rows")
	fmt.Fprintf(b, "\n## Rule set, no rows copied (%d)\n\n", len(emptyCols))
	if len(emptyCols) == 0 {
		b.WriteString("None.\n")
	} else {
		var er [][]string
		for _, c := range emptyCols {
			er = append(er, []string{"`" + c.ID() + "`", "`" + c.Method + "`", fmtEffective(c.Effective)})
		}
		mdTable(b, []string{"Column", "Method", "Options"}, er)
	}

	notMasked := func(title string, statuses []string, header []string, row func(c *MaskColumn) []string) {
		var rows [][]string
		for _, c := range a.Columns {
			if contains(statuses, c.Status) {
				rows = append(rows, row(c))
			}
		}
		fmt.Fprintf(b, "\n## %s (%d)\n\n", title, len(rows))
		if len(rows) == 0 {
			b.WriteString("None.\n")
			return
		}
		mdTable(b, header, rows)
	}
	start("not_masked")
	notMasked("Sensitive-looking, NOT masked", []string{MaskNoRule, MaskNotApplied}, []string{"Column", "Category", "Rule", "Rows", "Reason"},
		func(c *MaskColumn) []string {
			return []string{"`" + c.ID() + "`", dash(c.Category), dash(c.Method), fmtCount(c.Rows), c.Note}
		})
	start("kept")
	notMasked("Kept by the DBA", []string{MaskKept}, []string{"Column", "Category", "Rows", "Reason"},
		func(c *MaskColumn) []string {
			return []string{"`" + c.ID() + "`", dash(c.Category), fmtCount(c.Rows), dash(c.Note)}
		})
	start("not_sensitive")
	notMasked("Marked not sensitive by the DBA", []string{MaskNotSensitive}, []string{"Column", "Detected as"},
		func(c *MaskColumn) []string { return []string{"`" + c.ID() + "`", dash(c.Category)} })

	// definitions copied from the source to review (BUG-003)
	start("definition_review")
	fmt.Fprintf(b, "\n## Definitions to review (%d)\n\n", len(a.DefinitionReview))
	if len(a.DefinitionReview) == 0 {
		b.WriteString("None: no copied function, view, trigger, rule or policy still mentions the source schema or builds SQL at run time.\n")
	} else {
		b.WriteString("Copied definitions that still mention the source schema, or build SQL at run time (their schema names cannot be rewritten). " +
			"In the source database such code can still read or write the source schema: check each one.\n\n")
		for _, r := range a.DefinitionReview {
			fmt.Fprintf(b, "- %s\n", r)
		}
	}
	if len(a.DefinitionChanges) > 0 {
		// 1.5.1: rewrites that change what a definition refers to, made by the tool
		fmt.Fprintf(b, "\n**Changed by pgTestBuilder (%d):** definitions whose meaning the tool changed so they work on the target "+
			"schema. Check that this is what the test database needs.\n\n", len(a.DefinitionChanges))
		for _, r := range a.DefinitionChanges {
			fmt.Fprintf(b, "- %s\n", r)
		}
	}

	// Build context
	start("tables")
	fmt.Fprintf(b, "\n## Tables (%d)\n\n", len(a.Tables))
	var tr [][]string
	for _, t := range a.Tables {
		cls := string(t.Class)
		if t.Class == ClassParent {
			cls = "parent only"
		}
		if t.Class == ClassStructure {
			cls = "structure only (no rows)"
		}
		if t.Class == ClassDriving {
			cls = fmt.Sprintf("driving %g%%", t.Percent)
		}
		tr = append(tr, []string{"`" + t.Name + "`", dash(cls), fmtCount(t.Rows)})
	}
	mdTable(b, []string{"Table", "Class", "Rows copied"}, tr)
	start("virtual_fks")
	fmt.Fprintf(b, "\n## Virtual foreign keys (%d)\n\n", len(a.VirtualFKs))
	if len(a.VirtualFKs) == 0 {
		b.WriteString("None.\n")
	} else {
		var vr [][]string
		for _, v := range a.VirtualFKs {
			vr = append(vr, []string{"`" + v.Name + "`", fmt.Sprintf("`%s(%s)` → `%s(%s)`", v.Child, strings.Join(v.ChildColumns, ", "),
				v.Parent, strings.Join(v.ParentColumns, ", ")), orphanLabel(v.Orphans), dash(v.Condition)})
		}
		mdTable(b, []string{"Name", "Relation", "Orphans", "Condition"}, vr)
	}
	start("footer")
	fmt.Fprintf(b, "\n---\n*Written by pgTestBuilder %s. The report holds no data values and not the Build key.*\n", version)
	secs[cur] = b.String()

	fields = map[string]string{
		"schema":              a.TargetSchema,
		"source_schema":       a.SourceSchema,
		"build_time":          a.Time.Format("2006-01-02 15:04:05 MST"),
		"date":                a.Time.Format("2006-01-02"),
		"source":              a.Source,
		"source_server":       a.SourceServer,
		"source_indexes":      dash(a.SourceIndexes),
		"not_valid_fks":       dash(a.NotValidFKs),
		"source_identity":     dash(a.SourceIdentity),
		"target_identity":     dash(a.TargetIdentity),
		"external_dropped":    dash(a.ExternalDropped),
		"release_check":       dash(a.ReleaseCheck),
		"diagnostic_log":      diagText(a.DiagnosticLog),
		"profile_saved":       dash(a.ProfileSaved),
		"logins":              dash(a.Logins),
		"source_connection":   dash(a.SourceConnection),
		"target_connection":   dash(a.TargetConnection),
		"partial_count":       fmt.Sprint(a.partialCount()),
		"target":              a.Target,
		"seed":                fmt.Sprint(a.Seed),
		"rows_copied":         fmtCount(copied),
		"policy":              a.Policy,
		"policy_fingerprint":  a.PolicyFingerprint,
		"policy_status":       a.PolicyStatus,
		"locale":              a.Locale,
		"locales":             a.Locales,
		"os_user":             a.OSUser,
		"build_key":           a.BuildKey,
		"detect":              detect,
		"masked_count":        fmt.Sprint(a.Counts[MaskMasked]),
		"kept_count":          fmt.Sprint(a.Counts[MaskKept]),
		"not_sensitive_count": fmt.Sprint(a.Counts[MaskNotSensitive]),
		"not_masked_count":    fmt.Sprint(a.Counts[MaskNoRule] + a.Counts[MaskNotApplied]),
		"table_count":         fmt.Sprint(len(a.Tables)),
	}
	if a.Timing != nil {
		fields["total_time"] = a.Timing.Total.Round(time.Second).String()
	}
	return order, secs, fields
}

// Markdown is the report in the default layout.
func (a *MaskAudit) Markdown() string {
	order, secs, _ := a.mdSections()
	var b strings.Builder
	for _, n := range order {
		b.WriteString(secs[n])
	}
	return b.String()
}

var (
	mdPlaceholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)
	mdComment     = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// MarkdownFrom fills a template: {{name}} is replaced by a section or field;
// unknown names are left as they are, so a typo stays visible. Text inside
// HTML comments (<!-- ... -->) is copied unchanged, so a template can document
// its placeholders.
func (a *MaskAudit) MarkdownFrom(tpl string) string {
	_, secs, fields := a.mdSections()
	fill := func(t string) string {
		return mdPlaceholder.ReplaceAllStringFunc(t, func(m string) string {
			name := mdPlaceholder.FindStringSubmatch(m)[1]
			if v, ok := secs[name]; ok {
				return strings.Trim(v, "\n")
			}
			if v, ok := fields[name]; ok {
				return v
			}
			return m
		})
	}
	var b strings.Builder
	last := 0
	for _, c := range mdComment.FindAllStringIndex(tpl, -1) {
		b.WriteString(fill(tpl[last:c[0]]))
		b.WriteString(tpl[c[0]:c[1]])
		last = c[1]
	}
	b.WriteString(fill(tpl[last:]))
	return b.String()
}

// policyNote is the policy status for the Policy row: only a change is worth a note.
func policyNote(status string) string {
	if status == "" || strings.HasPrefix(status, "the rules were saved with") {
		return ""
	}
	return "; **" + status + "**"
}

// partialCount: masked columns that are only partially masked.
func (a *MaskAudit) partialCount() int {
	n := 0
	for _, c := range a.Columns {
		if c.Status == MaskMasked && c.Partial {
			n++
		}
	}
	return n
}

// diagText: the diagnostic logging line of the audit report.
func diagText(path string) string {
	if path == "" {
		return "off"
	}
	return "was on: " + path + " (may contain data values; kept only for the user who ran the Build)"
}

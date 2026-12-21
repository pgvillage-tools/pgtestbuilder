package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

type appUI struct {
	a fyne.App
	w fyne.Window

	policyChanges []PolicyChange // what a changed masking policy changes for this schema (see policychange.go)
	profNew       bool           // the profile was started from the suggestions (no file yet)

	srcForm, tgtForm *connForm
	src, tgt         ConnSettings
	srcInfo          ServerInfo
	tgtOK            bool // target checked in this session
	tgtState         TargetState
	tgtInfo          ServerInfo    // the target as checked (cluster, database, label)
	buildDrop        *dropDecision // objects in other schemas the DBA accepted in the Build confirmation
	buildOverride    string        // the DBA's reason to build despite the release check ("" = it passed)

	cat     *Catalog
	graph   *Graph // relationships as followed: real FKs + virtual FKs
	sugg    map[string]Suggestion
	orphans map[string]OrphanResult // last orphan count per virtual FK
	choices map[string]*TableChoice
	prof    *Profile
	profDir string
	data    dataDirInfo // the data folder (profiles/, policies/, locales/, audit/)
	// the profile file as it was when loaded or last saved (zero: no file), to
	// notice when someone else saved it in the meantime (shared data folder)
	profFileTime time.Time
	dirty        bool

	srcLabel, tgtLabel, profLabel, status *widget.Label
	srcBtn, tgtBtn, saveBtn, resetBtn     *widget.Button
	calcBtn, buildBtn, structBtn          *widget.Button
	seed                                  *widget.Entry
	tables                                *tablesView
	rels                                  *relationsView
	preview                               *previewView
	previewTab                            *container.TabItem
	mask                                  *maskingView
	policy                                *MaskPolicy
	cols                                  map[string]*ColInfo // masking: per "table.column"
	maskEditing                           bool                // a change made in the Masking tab itself
	maskPlanCache                         *Masker             // masking decisions for the tab (rebuilt after every change)
	reachCache                            map[string]bool     // Unreached for the Tables tab (nil = work it out again)
	reachDone                             bool
	tabs                                  *container.AppTabs
	calcCancel                            context.CancelFunc // set while Calculate runs
	buildCancel                           context.CancelFunc // set while Build runs
	buildAfterTarget                      bool               // Build was clicked before the target was checked
	progress                              *widget.ProgressBar

	logLines  []string // everything that was logged
	logView   []string // the lines shown (after the filter)
	logList   *widget.List
	logFilter *widget.Entry

	// detailed log (dlog.go): the file of this session (nil = not used yet)
	dlogFile    *detailLog
	dlogCheck   *widget.Check
	diagFile    *detailLog    // 1.5.0: the diagnostic log of this session (nil = never on)
	superuserBy string        // 1.5.0: who chose to continue with a superuser login ("" = not asked)
	diagCheck   *widget.Check // diagnostic logging, off at every start
	dlogLabel   *widget.Label

	// temporary source indexes (ui_srcidx.go): created in this session (dropped
	// after the Build), left by a crash and kept (dropped with the button only),
	// "Don't ask again in this session", and the button shown while any exist
	srcIdx      []*SourceIndex
	srcIdxKept  []*SourceIndex
	srcIdxNoAsk bool
	srcIdxBtn   *widget.Button
}

func newUI(a fyne.App, w fyne.Window) *appUI {
	p := a.Preferences()
	d := findDataDir() // see datadir.go
	dataShared = d.Shared
	if d.Shared {
		setSharedUmask() // own new files stay group-writable (Linux, macOS)
	}
	return &appUI{
		a: a, w: w,
		srcForm: newConnForm(p, "src."),
		tgtForm: newConnForm(p, "tgt."),
		data:    d,
		profDir: filepath.Join(d.Dir, "profiles"),
	}
}

// logDataDir says at the start which data folder is used and why, after three
// fixed lines about the tool.
func (u *appUI) logDataDir() {
	u.log("pgTestBuilder " + version + " — small, safe test databases from production data")
	u.log("Maintained with love by Nibble IT | Postgres Professionals")
	u.log("The source is only read, unless you approve temporary indexes; every Build runs in one transaction.")
	u.log("Data folder: " + u.data.Dir + " (" + u.data.Why + "); OS user " + osUser())
	if w, fix := dataFolderWarning(u.data.Dir, u.data.Shared); w != "" {
		u.log("⚠ " + w)
		u.log("    To close them: " + fix)
	}
	if u.data.Warning != "" {
		u.log("Data folder warning: " + u.data.Warning)
	}
}

func (u *appUI) build() fyne.CanvasObject {
	bold := fyne.TextStyle{Bold: true}

	// --- connections
	u.srcLabel = widget.NewLabel("not connected")
	u.tgtLabel = widget.NewLabel("not set")
	u.srcBtn = widget.NewButton("Change...", func() { u.showSourceLogin(false) })
	u.tgtBtn = widget.NewButton("Target...", u.showTargetLogin)
	u.tgtBtn.Disable()
	conns := container.New(layout.NewFormLayout(),
		widget.NewLabelWithStyle("Source:", fyne.TextAlignLeading, bold),
		container.NewBorder(nil, nil, nil, u.srcBtn, u.srcLabel),
		widget.NewLabelWithStyle("Target:", fyne.TextAlignLeading, bold),
		container.NewBorder(nil, nil, nil, u.tgtBtn, u.tgtLabel),
	)

	// --- profile
	u.profLabel = widget.NewLabel("-")
	u.profLabel.Truncation = fyne.TextTruncateEllipsis
	u.seed = widget.NewEntry()
	u.seed.SetPlaceHolder("random")
	u.seed.Validator = func(s string) error {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		if _, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64); err != nil {
			return errors.New("a positive whole number, or empty for random")
		}
		return nil
	}
	u.seed.OnChanged = func(string) { u.markDirty() }
	u.saveBtn = widget.NewButton("Save", func() { u.saveProfile() })
	u.resetBtn = widget.NewButton("Reset to suggestion", u.resetToSuggestion)
	dirBtn := widget.NewButton("Data folder", func() { u.openPath(u.data.Dir) })
	u.saveBtn.Disable()
	u.resetBtn.Disable()
	seedBox := container.NewGridWrap(fyne.NewSize(130, u.seed.MinSize().Height), u.seed)
	profBar := container.NewBorder(nil, nil,
		widget.NewLabelWithStyle("Profile:", fyne.TextAlignLeading, bold),
		container.NewHBox(widget.NewLabel("Seed:"), seedBox, u.saveBtn, u.resetBtn, dirBtn),
		u.profLabel)

	// --- tabs
	u.tables = newTablesView(u)
	u.rels = newRelationsView(u)
	u.preview = newPreviewView(u)
	u.mask = newMaskingView(u)
	u.previewTab = container.NewTabItem("Preview", u.preview.root)
	u.logList = widget.NewList(
		func() int { return len(u.logView) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i < len(u.logView) {
				o.(*widget.Label).SetText(u.logView[i])
			}
		},
	)
	u.tabs = container.NewAppTabs(
		container.NewTabItem("Tables", u.tables.root),
		container.NewTabItem("Relationships", u.rels.root),
		container.NewTabItem("Masking", u.mask.root),
		u.previewTab,
		container.NewTabItem("Log", u.buildLogTab()),
	)

	// --- bottom
	u.progress = widget.NewProgressBar()
	u.status = widget.NewLabel("Ready")
	u.calcBtn = widget.NewButton("Calculate", u.onCalculate)
	// shown only while temporary source indexes exist (ui_srcidx.go)
	u.srcIdxBtn = widget.NewButton("Drop temporary indexes", u.onDropSourceIndexes)
	u.srcIdxBtn.Hide()
	u.structBtn = widget.NewButton("Structure SQL", u.onStructureSQL)
	u.buildBtn = widget.NewButton("Build", u.onBuild)
	u.buildBtn.Importance = widget.HighImportance
	u.calcBtn.Disable()
	u.structBtn.Disable()
	u.buildBtn.Disable()
	bottom := container.NewVBox(
		u.progress,
		// the detailed log switch next to the runs it applies to (the Log tab has
		// its file, Open detailed log and the Log analyser)
		container.NewHBox(u.status, layout.NewSpacer(), u.srcIdxBtn, u.dlogCheck, u.calcBtn, u.structBtn, u.buildBtn),
	)

	top := container.NewVBox(conns, profBar, widget.NewSeparator())
	return container.NewBorder(top, bottom, nil, nil, u.tabs)
}

// log is safe to call from any goroutine.
func (u *appUI) log(msg string) {
	msg = redactValues(msg) // never data values in the Log (DATA-003)
	dlog("log", "", -1, -1, msg)
	line := time.Now().Format("15:04:05") + "  " + msg
	fyne.Do(func() {
		for _, l := range strings.Split(line, "\n") {
			u.logLines = append(u.logLines, l)
			if u.logMatches(l) {
				u.logView = append(u.logView, l)
			}
		}
		u.logList.Refresh()
		u.logList.ScrollToBottom()
	})
}

// ---------------------------------------------------------------- source / target state

func (u *appUI) setSource(c ConnSettings, info ServerInfo, cat *Catalog) {
	changed := c.Host != u.src.Host || c.Port != u.src.Port || c.Database != u.src.Database || c.Schema != u.src.Schema
	if changed {
		// the temporary indexes belong to the previous source: drop them there
		u.dropSourceIndexes(nil)
		u.srcIdxNoAsk, u.srcIdxKept = false, nil // kept leftovers stay on the previous source
		u.updateSrcIdxBtn()
	}
	u.src, u.srcInfo, u.cat = c, info, cat
	u.srcLabel.SetText(fmt.Sprintf("%s  %s %s  (PostgreSQL %s, %d tables, %d foreign keys)",
		c, schemaWord(c.Schema), c.Schema, info.Version, len(cat.Names), len(cat.FKs)))
	u.log(fmt.Sprintf("Read %s %s: %d tables, %d foreign keys", schemaWord(c.Schema), c.Schema, len(cat.Names), len(cat.FKs)))
	if cat.Multi() {
		between, outside := 0, 0
		for _, f := range cat.FKs {
			switch {
			case !cat.Internal(f):
				outside++
			case !strings.HasPrefix(f.Child, f.ParentSchema+"."):
				between++
			}
		}
		u.log(fmt.Sprintf("Foreign keys between the selected schemas: %d (followed and recreated); to other schemas: %d (left out)", between, outside))
	}

	if changed {
		u.checkLeftoverIndexes()
	}
	if changed || u.prof == nil {
		u.tgtOK = false
		u.orphans = map[string]OrphanResult{}
		u.loadProfile()
	} else {
		// Same source again (e.g. reconnect): keep the user's choices, refresh the catalog.
		u.graph = BuildGraph(cat, u.prof)
		u.reachDone = false
		u.sugg = Suggest(cat, u.graph)
		choices := SuggestedChoices(cat, u.sugg)
		for n, ch := range u.choices {
			if _, ok := choices[n]; ok {
				choices[n] = ch
			}
		}
		u.choices = choices
	}
	u.updateTargetLabel()
	u.tgtBtn.Enable()
	u.saveBtn.Enable()
	u.resetBtn.Enable()
	u.calcBtn.Enable()
	u.structBtn.Enable()
	u.buildBtn.Enable()
	u.loadPolicy(false)
	u.tables.rebuild()
	u.rels.rebuild()
	u.preview.setStale()
}

// relationshipsChanged rebuilds the graph and the suggestions after a change to
// real or virtual FKs. Tables the user never changed follow the new suggestion.
func (u *appUI) relationshipsChanged() {
	old := u.sugg
	u.graph = BuildGraph(u.cat, u.prof)
	u.reachDone = false
	u.sugg = Suggest(u.cat, u.graph)
	for n, ch := range u.choices {
		if ch.Class == old[n].Class && ch.Class != ClassDriving {
			ch.Class = u.sugg[n].Class
		}
	}
	u.markDirty()
	u.tables.rebuild()
	u.rels.rebuild()
	u.recomputeColumns() // virtual FKs change which columns are key columns
}

func (u *appUI) setTarget(c ConnSettings, info ServerInfo, st TargetState) {
	u.tgt, u.tgtOK, u.tgtState, u.tgtInfo = c, true, st, info
	u.buildBtn.Enable()
	saved := c
	saved.Password = "" // the profile never holds a password, not even in memory
	if u.prof != nil && u.prof.Target != saved {
		u.prof.Target = saved
		u.markDirty()
	}
	u.updateTargetLabel()
	if st.SchemaExists {
		u.log(fmt.Sprintf("Target %s %s: %d existing objects; dropped and rebuilt on Build", schemaWord(c.Schema), c.Schema, st.Objects))
	}
}

func (u *appUI) updateTargetLabel() {
	switch {
	case u.tgtOK:
		u.tgtLabel.SetText(fmt.Sprintf("%s → %s", u.tgt, u.tgt.Schema))
	case u.prof != nil && u.prof.Target.IsSet():
		u.tgtLabel.SetText(fmt.Sprintf("%s → %s  (from profile, click Target... to connect)", u.prof.Target, u.prof.Target.Schema))
	default:
		u.tgtLabel.SetText("not set")
	}
}

// ---------------------------------------------------------------- profile

func (u *appUI) profilePath() string {
	return filepath.Join(u.profDir, ProfileFileName(u.src))
}

// loadProfile opens the profile of the current source, or starts a new one
// from the suggestions. It also builds the graph and the suggestions.
func (u *appUI) loadProfile() {
	path := u.profilePath()
	p, err := LoadProfile(path)
	if err != nil {
		u.log("Could not read profile: " + err.Error())
		dialog.ShowError(fmt.Errorf("could not read the profile, starting from the suggestions:\n%w", err), u.w)
	}
	fromFile := p != nil
	if !fromFile {
		p = NewProfile(u.src)
	}
	u.prof = p
	u.profNew = !fromFile
	u.profFileTime = fileModTime(path)
	u.graph = BuildGraph(u.cat, p)
	u.reachDone = false
	u.sugg = Suggest(u.cat, u.graph)
	u.seed.SetText("")

	if !fromFile {
		u.choices = SuggestedChoices(u.cat, u.sugg)
		u.dirty = true
		if err == nil {
			first := ""
			if m, _ := filepath.Glob(filepath.Join(u.profDir, "*.json")); len(m) == 0 {
				first = " (the first profile in " + u.profDir + ")"
			}
			u.log("New profile for " + u.src.Schema + first + ": table classes, relationships and masking rules " +
				"start from the suggestions; click Save to keep them")
		}
	} else {
		var notes []string
		u.choices, notes = p.ApplyTo(u.cat, u.sugg)
		if p.Seed != nil {
			u.seed.SetText(strconv.FormatUint(*p.Seed, 10))
		}
		u.dirty = len(notes) > 0
		u.log(fmt.Sprintf("Loaded profile %s (%d virtual FKs, %d FKs not followed)", path, len(p.VirtualFKs), len(p.DoNotFollow)))
		for _, n := range notes {
			u.log("Profile: " + n)
		}
	}
	u.updateProfileLabel()
}

func (u *appUI) markDirty() {
	u.maskPlanCache = nil // rules, classes or virtual FKs may have changed
	u.reachDone = false   // and which tables can get rows
	if u.preview != nil {
		u.preview.setStale() // any change makes the last calculation outdated
	}
	if u.mask != nil && u.cols != nil && !u.maskEditing {
		u.mask.rebuild() // table classes (Ignore) change the masking status
	}
	if u.rels != nil {
		u.rels.updateSugBtn() // and the suggestions that are shown
		if u.rels.fkList != nil {
			u.rels.fkList.Refresh() // "not followed (parent only)" follows the classes
			u.rels.vList.Refresh()
		}
	}
	if u.prof == nil || u.dirty {
		return
	}
	u.dirty = true
	u.updateProfileLabel()
}

func (u *appUI) updateProfileLabel() {
	if u.prof == nil {
		u.profLabel.SetText("-")
		return
	}
	t := u.profilePath()
	if u.dirty {
		t += "   (unsaved changes)"
	}
	u.profLabel.SetText(t)
}

// saveProfile validates and writes the profile. It returns false when nothing was saved.
func (u *appUI) saveProfile() bool { return u.saveProfileChecked(false) }

// saveProfileChecked saves the profile; unless overwrite is set, it first checks
// that nobody else saved the file since it was loaded (another user in the
// shared data folder, or another window).
func (u *appUI) saveProfileChecked(overwrite bool) bool {
	if u.prof == nil || u.cat == nil {
		return false
	}
	if cur := fileModTime(u.profilePath()); !overwrite && !cur.IsZero() && !cur.Equal(u.profFileTime) {
		what := "was saved at " + cur.Format("2006-01-02 15:04:05") + ", after you loaded it"
		if u.profFileTime.IsZero() {
			what = "was created at " + cur.Format("2006-01-02 15:04:05") + ", after you started this profile"
		}
		u.log("Profile " + u.profilePath() + " " + what + " (by another user or another window): not saved yet")
		dialog.ShowConfirm("Profile changed by someone else",
			"The profile\n"+u.profilePath()+"\n"+what+" (by another user or in another window).\n\n"+
				"Overwrite it with your version?\n(No: nothing is saved; connect to the schema again to load the other version.)",
			func(ok bool) {
				if ok {
					u.saveProfileChecked(true)
				}
			}, u.w)
		return false
	}
	if err := u.seed.Validate(); err != nil {
		dialog.ShowError(fmt.Errorf("seed: %w", err), u.w)
		return false
	}
	var bad []string
	for _, n := range u.cat.Names {
		if ch := u.choices[n]; ch.Class == ClassDriving && (ch.Percent <= 0 || ch.Percent > 100) {
			bad = append(bad, n)
		}
	}
	if len(bad) > 0 {
		dialog.ShowError(fmt.Errorf("enter a percentage between 0 and 100 for: %s", strings.Join(bad, ", ")), u.w)
		return false
	}

	p := u.prof
	p.Source = u.src
	if u.tgtOK {
		p.Target = u.tgt
	}
	p.Seed = nil
	if s := strings.TrimSpace(u.seed.Text); s != "" {
		v, _ := strconv.ParseUint(s, 10, 64)
		p.Seed = &v
	}
	p.Tables = make(map[string]TableChoice, len(u.choices))
	for n, ch := range u.choices {
		tc := *ch
		if tc.Class != ClassDriving {
			tc.Percent = 0
		}
		p.Tables[n] = tc
	}
	u.recordPolicy() // the policy these rules were reviewed with
	if err := p.Save(u.profilePath()); err != nil {
		u.log("Saving profile failed: " + err.Error())
		dialog.ShowError(err, u.w)
		return false
	}
	u.profFileTime = fileModTime(u.profilePath())
	u.dirty = false
	u.updateProfileLabel()
	if u.mask != nil {
		u.mask.updateSummary() // the release check: a reviewed policy change is no longer a problem
	}
	u.log("Saved profile " + u.profilePath())
	return true
}

// fileModTime is the modification time of a file (zero when it does not exist).
func fileModTime(path string) time.Time {
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

func (u *appUI) resetToSuggestion() {
	if u.cat == nil {
		return
	}
	dialog.ShowConfirm("Reset to suggestion",
		"Replace all table classes and percentages with the tool's suggestion?\n(The profile file changes only when you click Save.)",
		func(ok bool) {
			if !ok {
				return
			}
			u.choices = SuggestedChoices(u.cat, u.sugg)
			u.dirty = false
			u.markDirty()
			u.tables.rebuild()
			u.log("Table classes reset to the suggestion")
		}, u.w)
}

// onClose asks what to do with unsaved profile changes.
func (u *appUI) onClose() {
	u.askDetailLog(u.closeAfterProfile)
}

// closeAfterProfile asks about unsaved profile changes and closes.
func (u *appUI) closeAfterProfile() {
	if !u.dirty || u.prof == nil {
		u.quit()
		return
	}
	var d dialog.Dialog
	save := widget.NewButton("Save and quit", func() {
		d.Hide()
		if u.saveProfile() {
			u.quit()
		}
	})
	save.Importance = widget.HighImportance
	discard := widget.NewButton("Quit without saving", func() { d.Hide(); u.quit() })
	cancel := widget.NewButton("Cancel", func() { d.Hide() })
	d = dialog.NewCustomWithoutButtons("Unsaved changes",
		container.NewVBox(
			widget.NewLabel("The profile has unsaved changes."),
			container.NewHBox(layout.NewSpacer(), cancel, discard, save),
		), u.w)
	d.Show()
}

// ---------------------------------------------------------------- log tab

// buildLogTab adds a filter and Copy / Save as to the log list (list lines
// cannot be selected in Fyne, so these are the way to get the text out).
func (u *appUI) buildLogTab() fyne.CanvasObject {
	u.logFilter = widget.NewEntry()
	u.logFilter.SetPlaceHolder("Filter, e.g. Slow")
	u.logFilter.OnChanged = func(string) {
		u.logView = u.logView[:0]
		for _, l := range u.logLines {
			if u.logMatches(l) {
				u.logView = append(u.logView, l)
			}
		}
		u.logList.Refresh()
		u.logList.ScrollToBottom()
	}
	copyBtn := widget.NewButton("Copy", func() {
		u.w.Clipboard().SetContent(strings.Join(u.logView, "\n"))
		u.status.SetText(fmt.Sprintf("Copied %d log lines to the clipboard", len(u.logView)))
	})
	exportBtn := widget.NewButton("Export log...", func() {
		lines := append([]string(nil), u.logView...)
		d := dialog.NewFileSave(func(wc fyne.URIWriteCloser, err error) {
			if err != nil || wc == nil {
				return
			}
			defer wc.Close()
			if _, err := wc.Write([]byte(strings.Join(lines, "\n") + "\n")); err != nil {
				dialog.ShowError(err, u.w)
				return
			}
			u.status.SetText(fmt.Sprintf("Exported %d log lines to %s", len(lines), wc.URI().Path()))
		}, u.w)
		d.SetFileName("pgTestBuilder_log_" + time.Now().Format("2006-01-02_1504") + ".txt")
		d.Show()
	})
	clearBtn := widget.NewButton("Clear", func() {
		dialog.ShowConfirm("Clear log",
			fmt.Sprintf("Remove all %d log lines?\nThis cannot be undone: use Export log... first if you want to keep them.", len(u.logLines)),
			func(ok bool) {
				if !ok {
					return
				}
				u.logLines, u.logView = nil, nil
				u.logList.Refresh()
				u.status.SetText("Log cleared")
			}, u.w)
	})
	tools := container.NewBorder(nil, nil, nil, container.NewHBox(copyBtn, exportBtn, clearBtn), u.logFilter)
	u.dlogLabel = widget.NewLabel("Detailed log: off (switch it on with \"Detailed log to file\" next to Calculate)")
	u.dlogLabel.Truncation = fyne.TextTruncateEllipsis
	u.dlogCheck = widget.NewCheck("Detailed log to file", u.setDetailLog) // off at every start
	openBtn := widget.NewButton("Open detailed log", u.openDetailLog)
	analyseBtn := widget.NewButton("Log analyser", u.onLogAnalyser)
	u.diagCheck = widget.NewCheck("Diagnostic: include error details and full SQL (may contain data values)", u.setDiagnostic)
	detail := container.NewVBox(container.NewBorder(nil, nil, container.NewHBox(openBtn, analyseBtn), nil, u.dlogLabel), u.diagCheck)
	return container.NewBorder(container.NewVBox(tools, detail), nil, nil, nil, u.logList)
}

// logMatches reports whether a line passes the log filter (case-insensitive).
func (u *appUI) logMatches(line string) bool {
	if u.logFilter == nil {
		return true
	}
	f := strings.ToLower(strings.TrimSpace(u.logFilter.Text))
	return f == "" || strings.Contains(strings.ToLower(line), f)
}

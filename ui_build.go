package main

import (
	"context"
	"errors"
	"fmt"
	"fyne.io/fyne/v2/theme"
	"image/color"
	"math/rand/v2"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// ignoredTables lists the tables with class Ignore.
func (u *appUI) ignoredTables() []string { return u.tablesOfClass(ClassIgnore) }

// structureTables lists the tables with class Structure only.
func (u *appUI) structureTables() []string { return u.tablesOfClass(ClassStructure) }

func (u *appUI) tablesOfClass(c Class) []string {
	var out []string
	for _, n := range u.cat.Names {
		if u.choices[n].Class == c {
			out = append(out, n)
		}
	}
	return out
}

func (u *appUI) targetSchema() string {
	if u.tgtOK {
		return u.tgt.Schema
	}
	return defaultTargetSchema(u.src.Schema)
}

func (u *appUI) setBuildBusy(busy bool) {
	for _, b := range []*widget.Button{u.structBtn, u.calcBtn, u.srcBtn, u.tgtBtn} {
		if busy {
			b.Disable()
		} else {
			b.Enable()
		}
	}

}

// ---------------------------------------------------------------- Structure SQL

func (u *appUI) onStructureSQL() {
	if u.cat == nil {
		return
	}
	src, version, tgt, owner, ignored, structOnly := u.src, u.srcInfo.VersionNum, u.targetSchema(), u.src.User, u.ignoredTables(), u.structureTables()
	done := u.busy("Reading the structure...", fmt.Sprintf("%s  %s %s", src, schemaWord(src.Schema), src.Schema))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		plan, err := ReadStructurePlan(ctx, src, version, tgt, owner, ignored, structOnly)
		fyne.Do(func() {
			done()
			if err != nil {
				u.log("Reading the structure failed: " + err.Error())
				dialog.ShowError(err, u.w)
				return
			}
			u.log("Structure of " + src.Schema + ": " + plan.Summary())
			if u.tgtOK && u.tgt.Schema == tgt {
				plan.External = u.tgtState.External
			}
			u.showScript(plan)
		})
	}()
}

func (u *appUI) showScript(plan *StructurePlan) {
	script := plan.Script("Build copies the selected rows here (COPY from the source, in the same transaction).")
	lines := strings.Split(script, "\n")

	// A text box lays out all its text before it can draw: with a large script
	// (krdba: 824 functions, tens of thousands of lines) the window stopped
	// responding. Up to scriptBoxMaxLines the text box (to select part of the
	// text); larger scripts in a list that only draws the lines in view.
	var box fyne.CanvasObject
	info := widget.NewLabel(fmt.Sprintf("%s → %s: %s", plan.Src, plan.Tgt, plan.Summary()))
	info.Truncation = fyne.TextTruncateEllipsis
	top := container.NewVBox(info)
	if len(lines) <= scriptBoxMaxLines && len(script) <= scriptBoxMaxBytes {
		e := widget.NewMultiLineEntry()
		e.SetText(script)
		e.TextStyle = fyne.TextStyle{Monospace: true}
		e.Wrapping = fyne.TextWrapOff
		box = e
	} else {
		box = linesList(lines, true)
		top.Add(widget.NewLabel(fmt.Sprintf("%s lines (%s): shown read-only; Copy to clipboard or Save as... gives the whole script.",
			fmtCount(int64(len(lines))), fmtBytes(int64(len(script))))))
	}
	if len(plan.Warnings) > 0 {
		warn := make([]string, len(plan.Warnings))
		for i, w := range plan.Warnings {
			warn[i] = "⚠ " + w
		}
		top.Add(sizedBox(linesList(warn, false), 110))
	}
	copyBtn := widget.NewButton("Copy to clipboard", func() { u.w.Clipboard().SetContent(script) })
	saveBtn := widget.NewButton("Save as...", func() {
		d := dialog.NewFileSave(func(wc fyne.URIWriteCloser, err error) {
			if err != nil || wc == nil {
				return
			}
			defer wc.Close()
			if _, err := wc.Write([]byte(script)); err != nil {
				dialog.ShowError(err, u.w)
				return
			}
			u.log("Saved structure script to " + wc.URI().Path())
		}, u.w)
		d.SetFileName(schemaSetName(plan.TargetSchemas()) + "_structure.sql")
		d.Show()
	})
	content := container.NewBorder(top, container.NewHBox(copyBtn, saveBtn), nil, nil, box)
	d := dialog.NewCustom("Structure SQL", "Close", content, u.w)
	d.Resize(fyne.NewSize(1000, 700))
	d.Show()
}

// The Structure SQL window: up to these sizes the script is shown in a text box.
const (
	scriptBoxMaxLines = 3000
	scriptBoxMaxBytes = 200 << 10
)

// linesList shows text lines in a list that only draws the rows in view, so a
// very long text keeps the window responsive.
func linesList(lines []string, mono bool) *widget.List {
	return widget.NewList(
		func() int { return len(lines) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.TextStyle = fyne.TextStyle{Monospace: mono}
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i < len(lines) {
				o.(*widget.Label).SetText(strings.ReplaceAll(lines[i], "\t", "    "))
			}
		})
}

// sizedBox gives an object a fixed minimum height (a list has almost none).
func sizedBox(o fyne.CanvasObject, h float32) fyne.CanvasObject {
	r := canvas.NewRectangle(color.Transparent)
	r.SetMinSize(fyne.NewSize(0, h))
	return container.NewStack(r, o)
}

// ---------------------------------------------------------------- Build

func (u *appUI) onBuild() {
	if u.buildCancel != nil {
		dlogf("action", "", "Build: Cancel clicked")
		u.buildCancel()
		return
	}
	if u.cat == nil {
		return
	}
	if !u.tgtOK {
		// The target is checked once per session (rights, owner role, not the
		// source itself): ask for it now and continue with the build afterwards.
		u.buildAfterTarget = true
		u.showTargetLogin()
		return
	}
	tgt := u.tgt
	ext := u.tgtState.External
	others := "No objects in other schemas depend on it (checked)."
	if len(ext) > 0 {
		others = fmt.Sprintf("⚠ %d object(s) in OTHER schemas depend on it and are dropped too (see below).", len(ext))
	}
	now := "does not exist yet; it will be created."
	if u.tgtState.SchemaExists {
		now = fmt.Sprintf("exists with %d objects.\nEVERYTHING in it is dropped (DROP SCHEMA ... CASCADE).\n%s", u.tgtState.Objects, others)
	}
	rows := "Rows: not calculated yet (click Calculate first to see them in Preview)."
	if r := u.preview.res; r != nil && !u.preview.stale {
		sel, _ := r.Totals()
		rows = fmt.Sprintf("Rows: %s in %d tables, as in Preview (seed %d).", fmtCount(sel), len(r.Order), r.Seed)
	}
	what, confirmName := fmt.Sprintf("Schema %q", tgt.Schema), tgt.Schema
	if list := tgt.SchemaList(); len(list) > 1 {
		confirmName = list[0]
		what = "Schemas " + tgt.Schema + ":"
		if u.tgtState.SchemaExists {
			now = fmt.Sprintf("together have %d objects.\nEVERYTHING in them is dropped (DROP SCHEMA ... CASCADE).\n%s", u.tgtState.Objects, others)
		} else {
			now = "do not exist yet; they will be created."
		}
	}
	prompt := "Type the schema name to confirm:"
	if confirmName != tgt.Schema {
		prompt = fmt.Sprintf("Type the first schema name (%s) to confirm:", confirmName)
	}
	msg := widget.NewLabel(fmt.Sprintf("Target: %s\n%s %s\n\n"+
		"All objects are rebuilt and the selected rows are copied.\n%s\n\n"+
		"Everything runs in one transaction:\non an error or Cancel the target stays as it is.\n\n"+
		"%s", tgt, what, now, rows, u.maskBuildNote()))
	content := container.NewVBox(msg)
	if u.tgtState.SameDatabase || u.tgtState.MaybeSame {
		// BUG-003: code copied into the source database can still reach the source schema
		same := widget.NewLabel("⚠ Same database as the source: copied functions, views and triggers that still mention the " +
			"source schema, or build SQL at run time, are listed as warnings in the Log and the audit report " +
			"(Definitions to review). Structure SQL shows them before the Build.")
		same.Wrapping = fyne.TextWrapWord
		content.Add(same)
	}
	// the entries stay fixed below the scrolling information, next to the buttons
	inputs := container.NewVBox()
	// first what is dropped (and why), then the confirmation: typing the name is the last step
	reason := widget.NewEntry()
	if len(ext) > 0 {
		// objects in other schemas: listed, and only dropped with a stated reason
		list := widget.NewLabel(strings.Join(ext, "\n"))
		reason.SetPlaceHolder("why these may be dropped (required; goes into the Log and the audit report)")
		content.Add(widget.NewLabelWithStyle(fmt.Sprintf("Objects in other schemas that are dropped too (%d):", len(ext)),
			fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		content.Add(sizedBox(container.NewVScroll(list), 110))
		inputs.Add(widget.NewLabel("Drop them too? Type the reason, or Cancel and remove the dependency first:"))
		inputs.Add(reason)
	}
	// the release check (release.go): problems are listed; fix them first, or
	// build anyway with a stated reason (the DBA decides, the decision is recorded)
	rc := u.releaseCheck()
	override := widget.NewEntry()
	if !rc.OK() {
		mode := ""
		if rc.Strict {
			mode = ", strict privacy mode"
		}
		content.Add(widget.NewLabelWithStyle(fmt.Sprintf("⚠ Release check: %d problem(s)%s:", len(rc.Problems), mode),
			fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		content.Add(widget.NewLabel("• " + strings.Join(rc.Summary(), "\n• ")))
		list := widget.NewLabel(strings.Join(rc.Lines(10), "\n"))
		content.Add(sizedBox(container.NewVScroll(list), 120))
		inputs.Add(widget.NewLabel("Fix first (Masking tab), or build anyway: type the reason:"))
		override.SetPlaceHolder("why this Build may go ahead (required; goes into the Log and the audit report)")
		inputs.Add(override)
	}
	typed := widget.NewEntry()
	typed.SetPlaceHolder(confirmName)
	inputs.Add(widget.NewLabel(prompt))
	inputs.Add(typed)
	// a problem is shown here, in the dialog, which stays open
	problem := widget.NewLabel("")
	problem.Importance = widget.DangerImportance
	problem.Wrapping = fyne.TextWrapWord
	problem.Hide()
	// not in content: with the release check the content scrolls, and the
	// message must stay visible next to the buttons

	var d dialog.Dialog
	cancelBtn := widget.NewButtonWithIcon("Cancel", theme.CancelIcon(), func() { d.Hide() })
	buildBtn := widget.NewButtonWithIcon("Build", theme.ConfirmIcon(), func() {
		say := func(text string, focus fyne.Focusable) {
			problem.SetText(text)
			problem.Show()
			u.w.Canvas().Focus(focus)
		}
		if len(ext) > 0 && strings.TrimSpace(reason.Text) == "" {
			say(fmt.Sprintf("Type the reason to drop the %d object(s) in other schemas, or Cancel.", len(ext)), reason)
			return
		}
		if !rc.OK() && strings.TrimSpace(override.Text) == "" {
			say("Type the reason to build despite the release check, or Fix first.", override)
			return
		}
		if got := strings.TrimSpace(typed.Text); got != confirmName {
			if got == "" {
				say(fmt.Sprintf("Type %s to confirm.", confirmName), typed)
			} else {
				say(fmt.Sprintf("The typed name %q is not %q.", got, confirmName), typed)
			}
			return
		}
		d.Hide()
		u.buildDrop = nil
		u.buildOverride = ""
		if !rc.OK() {
			u.buildOverride = strings.TrimSpace(override.Text)
			u.log(fmt.Sprintf("Build: release check %d problem(s), built anyway by %s: %s\n%s", len(rc.Problems), osUser(),
				u.buildOverride, strings.Join(rc.Lines(0), "\n")))
		}
		if len(ext) > 0 {
			why := strings.TrimSpace(reason.Text)
			u.buildDrop = &dropDecision{Objects: append([]string(nil), ext...), Reason: why}
			u.log(fmt.Sprintf("Build: %d object(s) in other schemas are dropped too, accepted by %s: %s\n%s", len(ext), osUser(), why, strings.Join(ext, "\n")))
		}
		u.runBuild()
	})
	buildBtn.Importance = widget.HighImportance
	typed.OnSubmitted = func(string) { buildBtn.OnTapped() }
	buttons := container.NewHBox(cancelBtn)
	if !rc.OK() {
		buttons.Add(widget.NewButton("Fix first", func() {
			d.Hide()
			u.tabs.SelectIndex(2) // Masking
		}))
	}
	buttons.Add(buildBtn)
	d = dialog.NewCustomWithoutButtons("Build target schema",
		container.NewBorder(nil, container.NewVBox(inputs, problem, container.NewCenter(buttons)), nil, nil, container.NewVScroll(content)), u.w)
	h := float32(460)
	if len(ext) > 0 {
		h += 220
	}
	if !rc.OK() {
		h += 300
	}
	d.Resize(fyne.NewSize(700, min(h, 900)))
	d.Show()
	switch {
	case len(ext) > 0:
		u.w.Canvas().Focus(reason)
	case !rc.OK():
		u.w.Canvas().Focus(override)
	default:
		u.w.Canvas().Focus(typed)
	}
}

// buildSeed: the Seed field, else the seed of a current preview (so the build
// copies what Preview showed), else a new random seed.
func (u *appUI) buildSeed() uint64 {
	if t := strings.TrimSpace(u.seed.Text); t != "" {
		if v, err := strconv.ParseUint(t, 10, 64); err == nil {
			return v
		}
	}
	if r := u.preview.res; r != nil && !u.preview.stale {
		return r.Seed
	}
	return rand.Uint64() % 1_000_000_000
}

func (u *appUI) runBuild() {
	if err := u.seed.Validate(); err != nil {
		dialog.ShowError(fmt.Errorf("seed: %w", err), u.w)
		return
	}
	seed := u.buildSeed()
	x, err := NewSelector(u.cat, u.graph, u.prof, u.choices, seed, "pg_temp")
	if err != nil {
		dialog.ShowError(err, u.w)
		return
	}
	// temporary source indexes first, when they would help (ui_srcidx.go)
	u.withSourceIndexes(x, "Build", func() { u.runBuildWith(x, seed) })
}

func (u *appUI) runBuildWith(x *Selector, seed uint64) {
	masker, err := u.newMasker()
	if err != nil {
		dialog.ShowError(fmt.Errorf("masking: %w", err), u.w)
		return
	}
	var tr Transformer = PassThrough{}
	if masker.Active() {
		tr = masker
	}
	reg, err := loadTargetRegistry(u.registryDir())
	if err != nil {
		dialog.ShowError(fmt.Errorf("registered test targets: %w; nothing was done", err), u.w)
		return
	}
	guard := &BuildGuard{Source: u.srcInfo, Target: u.tgtInfo, SrcSchemas: u.src.SchemaList(), Tgt: u.tgt, Registry: reg, DropBy: osUser()}
	if dd := u.buildDrop; dd != nil {
		guard.External, guard.DropReason = dd.Objects, dd.Reason
	}
	pol, locale := u.policy, u.maskLocale()
	src, version, tgt, owner, ignored, structOnly := u.src, u.srcInfo.VersionNum, u.tgt, u.src.User, u.ignoredTables(), u.structureTables()
	srcProduct := u.srcInfo.Product
	srcIdxNote := SourceIndexAudit(u.srcIdx)
	ctx, cancel := context.WithCancel(context.Background())
	u.buildCancel = cancel
	u.setBuildBusy(true)
	u.buildBtn.SetText("Cancel")
	u.progress.SetValue(0)
	dlogBeginRun("build")
	u.log(fmt.Sprintf("=== Building %s → %s %s %s (owner %s, seed %d, OS user %s) ===", src.Schema, tgt, schemaWord(tgt.Schema), tgt.Schema, owner, seed, osUser()))
	mc := masker.Counts()
	u.log(fmt.Sprintf("Masking: %d columns masked, %d kept, %d not sensitive, %d sensitive-looking NOT masked (new random Build key)",
		mc[MaskMasked], mc[MaskKept], mc[MaskNotSensitive], mc[MaskNoRule]+mc[MaskNotApplied]))
	for _, w := range masker.Warnings() {
		u.log("Masking warning: " + w)
	}
	rc := CheckRelease(releaseInput{cat: u.cat, masker: masker, prof: u.prof, pol: u.policy,
		copied: func(t string) bool { return !u.tableGetsNoRows(t) }, newProfile: u.profNew})
	for _, w := range rc.Warnings {
		u.log("Masking warning: " + w)
	}
	releaseAudit := rc.Audit(osUser(), u.buildOverride)
	diag := u.diagnosticPath() // diagnostic logging on at the start of the Build
	profSaved := u.prof.SavedText()
	if u.dirty {
		profSaved = strings.TrimPrefix(profSaved+"; built with unsaved changes", "; ")
	}
	start := time.Now()
	x.SetSlowLog(func(s string) { u.log("Slow: " + s) })
	x.SetProgress(func(s string) { fyne.Do(func() { u.status.SetText(s) }) })

	go func() {
		var rep *BuildReport
		var res *SelectionResult
		plan, err := ReadStructurePlan(ctx, src, version, tgt.Schema, owner, ignored, structOnly)
		if err == nil {
			total := float64(len(plan.Pre) + len(plan.Post) + len(plan.Final) + len(plan.Owners) +
				len(plan.Tables) + len(x.Order) + 6)
			n := 0.0
			rep, res, err = BuildWithData(ctx, src, tgt, plan, x, tr, guard, func(s string) {
				n++
				fyne.Do(func() {
					u.status.SetText(s)
					u.progress.SetValue(min(n/total, 1))
				})
			})
		}
		// Check this before cancel() below: cancel() itself marks ctx as cancelled.
		cancelled := ctx.Err() != nil
		outcome := "done"
		switch {
		case cancelled:
			outcome = "cancelled"
		case err != nil:
			outcome = "failed"
			dlog("error", "", -1, -1, "Build failed: "+err.Error())
		}
		total := time.Since(start)
		fyne.Do(func() {
			// after the result lines below, so they carry the run label too
			defer dlogEndRun(outcome, total, runPhases(res, rep))
			// temporary source indexes live until the Build is done (or cancelled)
			defer u.dropSourceIndexes(nil)
			cancel()
			u.buildCancel = nil
			u.buildBtn.SetText("Build")
			u.setBuildBusy(false)
			if rep != nil {
				for _, w := range rep.Warnings {
					u.log("Build warning: " + w)
				}
			}
			switch {
			case cancelled:
				u.progress.SetValue(0)
				u.status.SetText("Cancelled")
				u.log("Build cancelled: the target was not changed")
			case err != nil:
				u.progress.SetValue(0)
				u.status.SetText("Build failed")
				u.log("Build failed, the target was not changed: " + err.Error())
				var ee *ExternalError
				if errors.As(err, &ee) {
					// new objects in other schemas since the target check: the next
					// Build confirmation lists them all, to decide again
					u.tgtState.External = append(append([]string(nil), u.tgtState.External...), ee.Objects...)
					dialog.ShowError(fmt.Errorf("the build stopped before changing anything.\n\n%s\n\nClick Build again to review them.", capFirst(err.Error())), u.w)
					break
				}
				dialog.ShowError(fmt.Errorf("the build failed and was rolled back; the target was not changed.\n\n%s", capFirst(err.Error())), u.w)
			default:
				u.progress.SetValue(1)
				u.buildDrop = nil
				u.tgtState = TargetState{SchemaExists: true, SameDatabase: u.tgtState.SameDatabase, MaybeSame: u.tgtState.MaybeSame,
					Objects: plan.Counts["table"] + plan.Counts["partition"] +
						plan.Counts["view"] + plan.Counts["materialized view"] + plan.Counts["sequence"]}
				took := time.Since(start).Round(time.Millisecond)
				sel, srcRows := res.Totals()
				u.preview.setResult(res) // Preview now shows exactly what was copied
				u.status.SetText(fmt.Sprintf("Built %s: %s rows in %s", tgt.Schema, fmtCount(sel), took))
				u.log(fmt.Sprintf("Built %s %s in %s: %s rows copied (of ~%s), seed %d; %s",
					schemaWord(tgt.Schema), tgt.Schema, took, fmtCount(sel), fmtCount(srcRows), res.Seed, plan.Summary()))
				u.log("Selection phases: " + PhasesText(res.Phases))
				u.log("Build phases: " + PhasesText(rep.Phases))
				auditNote, pdfPath := "", ""
				audit := NewMaskAudit(masker, src, tgt, res.Seed, pol, locale, res, AuditContext{
					Tables: u.cat.Names, Choices: u.choices, VirtualFKs: u.prof.VirtualFKs, DetectedAt: u.prof.DetectedAt,
					PolicyStatus: u.policyStatus(), Total: took, Report: rep, SourceServer: srcProduct,
					SourceIndexes: srcIdxNote, NotValidFKs: NotValidAudit(plan, rep),
					SourceIdentity: guard.Source.IdentityText(), TargetIdentity: guard.Target.IdentityText(), ExternalDropped: guard.DropAudit(),
					ReleaseCheck: releaseAudit, DiagnosticLog: diag,
					ProfileSaved:     profSaved,
					SourceConnection: guard.Source.Security.AuditText(), TargetConnection: guard.Target.Security.AuditText(),
					Logins: loginsAudit(src, tgt, guard.Source, guard.Target, u.superuserBy),
				})
				if path, err := audit.Write(u.auditDir()); err != nil {
					u.log("Masking audit report could not be written: " + err.Error())
					auditNote = "\n\n⚠ The masking audit report could not be written (see the Log)."
				} else {
					u.log("Masking audit report: " + path + " (also as .md, .pdf and .json)")
					for _, n := range audit.Notes {
						u.log("Masking audit report: " + n)
					}
					pdfPath = strings.TrimSuffix(path, ".txt") + ".pdf"
					auditNote = fmt.Sprintf("\n\nMasking: %d columns masked. Audit report (also as .txt, .md and .json):\n%s", mc[MaskMasked], pdfPath)
				}
				text := fmt.Sprintf("%s %s rebuilt in %s.\n\n%s rows copied into %d tables (seed %d).\n%s%s",
					strings.ToUpper(schemaWord(tgt.Schema)[:1])+schemaWord(tgt.Schema)[1:]+" "+tgt.Schema, map[bool]string{true: "were", false: "was"}[len(tgt.SchemaList()) > 1], took, fmtCount(sel), len(res.Order), res.Seed, plan.Summary(), auditNote)
				if n := len(rep.Warnings); n > 0 {
					text += fmt.Sprintf("\n\n%d warning(s), see the Log tab:\n• %s", n, strings.Join(firstN(rep.Warnings, 8), "\n• "))
				}
				u.showBuildFinished(text, pdfPath)
			}
		})
	}()
}

// showBuildFinished shows the result of a Build with buttons to open the PDF
// audit report and its folder (empty pdfPath: the report could not be written).
func (u *appUI) showBuildFinished(text, pdfPath string) {
	msg := widget.NewLabel(text)
	msg.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(msg)
	scroll.SetMinSize(fyne.NewSize(620, 300))
	var d dialog.Dialog
	closeBtn := widget.NewButton("Close", func() { d.Hide() })
	buttons := container.NewHBox()
	if pdfPath != "" {
		openBtn := widget.NewButton("Open PDF report", func() { u.openPath(pdfPath) })
		openBtn.Importance = widget.HighImportance
		buttons.Add(openBtn)
		buttons.Add(widget.NewButton("Open folder", func() { u.openPath(filepath.Dir(pdfPath)) }))
	}
	buttons.Add(closeBtn)
	d = dialog.NewCustomWithoutButtons("Build finished", container.NewBorder(nil, container.NewCenter(buttons), nil, nil, scroll), u.w)
	d.Show()
}

// openPath opens a file or folder with the program the system uses for it
// (Preview / Finder on macOS, the default PDF viewer / Explorer on Windows).
func (u *appUI) openPath(path string) {
	abs, err := filepath.Abs(path)
	if err == nil {
		p := filepath.ToSlash(abs)
		if !strings.HasPrefix(p, "/") {
			p = "/" + p // Windows: C:/... -> /C:/...
		}
		err = u.a.OpenURL(&url.URL{Scheme: "file", Path: p})
	}
	if err != nil {
		u.log("Could not open " + path + ": " + err.Error())
		dialog.ShowError(fmt.Errorf("could not open %s: %w", path, err), u.w)
	}
}

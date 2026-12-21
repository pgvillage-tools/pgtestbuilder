package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// connForm holds the entry fields of one login popup. The fields live as long
// as the app, so a reopened popup shows what was typed before.
type connForm struct {
	prefix                             string // preference key prefix: "src." or "tgt."
	host, port, db, user, pass, schema *widget.Entry
	ssl                                *widget.Select
	rootCert, cert, key                *widget.Entry     // 1.5.0: certificate files (paths)
	sslAuto                            bool              // the SSL mode follows the host (no mode chosen or saved yet)
	sslSetting                         bool              // the program sets the mode (not the user)
	schemaItem                         fyne.CanvasObject // the schema field, with a Choose... button for the source
	autoSchema                         string            // target: the default we filled in (follows host/database until the user types)
	watching                           bool              // target: host/port/database changes are watched
}

func newConnForm(p fyne.Preferences, prefix string) *connForm {
	f := &connForm{prefix: prefix}
	f.host = entry(p.StringWithFallback(prefix+"host", "localhost"))
	f.port = entry(p.StringWithFallback(prefix+"port", "5432"))
	f.db = entry(p.StringWithFallback(prefix+"database", "postgres"))
	f.user = entry(p.StringWithFallback(prefix+"user", "postgres"))
	f.pass = widget.NewPasswordEntry()
	f.schema = entry(p.StringWithFallback(prefix+"schema", ""))
	f.ssl = widget.NewSelect(sslModes, func(string) {
		if !f.sslSetting {
			f.sslAuto = false // the user's choice stays
		}
	})
	f.rootCert = entry(p.String(prefix + "sslrootcert"))
	f.rootCert.SetPlaceHolder("empty: the computer's trust store")
	f.cert = entry(p.String(prefix + "sslcert"))
	f.cert.SetPlaceHolder("only when the server asks for a client certificate")
	f.key = entry(p.String(prefix + "sslkey"))
	f.key.SetPlaceHolder("key of the client certificate")
	// SEC-005: a new login starts at verify-full for a network host, prefer for localhost
	if saved := p.String(prefix + "sslmode"); saved != "" {
		f.setSSL(saved)
	} else {
		f.sslAuto = true
		f.setSSL(defaultSSLMode(f.host.Text))
	}
	f.host.OnChanged = func(h string) {
		if f.sslAuto {
			f.setSSL(defaultSSLMode(h))
		}
	}
	return f
}

func (f *connForm) items(schemaLabel string) []*widget.FormItem {
	var schema fyne.CanvasObject = f.schema
	if f.schemaItem != nil {
		schema = f.schemaItem
	}
	return []*widget.FormItem{
		widget.NewFormItem("Host", f.host),
		widget.NewFormItem("Port", f.port),
		widget.NewFormItem("Database", f.db),
		widget.NewFormItem("User", f.user),
		widget.NewFormItem("Password", f.pass),
		widget.NewFormItem("SSL mode", f.ssl),
		widget.NewFormItem("CA certificate", f.rootCert),
		widget.NewFormItem("Client certificate", f.cert),
		widget.NewFormItem("Client key", f.key),
		widget.NewFormItem(schemaLabel, schema),
	}
}

func (f *connForm) get() ConnSettings {
	return ConnSettings{
		Host:     strings.TrimSpace(f.host.Text),
		Port:     strings.TrimSpace(f.port.Text),
		Database: strings.TrimSpace(f.db.Text),
		User:     strings.TrimSpace(f.user.Text),
		Password: f.pass.Text,
		SSLMode:  f.ssl.Selected,
		Schema:   strings.TrimSpace(f.schema.Text),

		SSLRootCert: strings.TrimSpace(f.rootCert.Text),
		SSLCert:     strings.TrimSpace(f.cert.Text),
		SSLKey:      strings.TrimSpace(f.key.Text),
	}
}

// set fills the fields; an empty password leaves the typed password alone.
func (f *connForm) set(c ConnSettings) {
	f.host.SetText(c.Host)
	f.port.SetText(c.Port)
	f.db.SetText(c.Database)
	f.user.SetText(c.User)
	if c.Password != "" {
		f.pass.SetText(c.Password)
	}
	if c.SSLMode != "" {
		f.sslAuto = false // a saved profile keeps its mode (no migration)
		f.setSSL(c.SSLMode)
	}
	f.rootCert.SetText(c.SSLRootCert)
	f.cert.SetText(c.SSLCert)
	f.key.SetText(c.SSLKey)
	f.schema.SetText(c.Schema)
}

// save remembers everything except the password.
func (f *connForm) save(p fyne.Preferences, c ConnSettings) {
	p.SetString(f.prefix+"host", c.Host)
	p.SetString(f.prefix+"port", c.Port)
	p.SetString(f.prefix+"database", c.Database)
	p.SetString(f.prefix+"user", c.User)
	p.SetString(f.prefix+"sslmode", c.SSLMode)
	p.SetString(f.prefix+"sslrootcert", c.SSLRootCert)
	p.SetString(f.prefix+"sslcert", c.SSLCert)
	p.SetString(f.prefix+"sslkey", c.SSLKey)
	p.SetString(f.prefix+"schema", c.Schema)
}

// setSSL sets the mode without counting it as the user's choice.
func (f *connForm) setSSL(mode string) {
	f.sslSetting = true
	f.ssl.SetSelected(mode)
	f.sslSetting = false
}

func entry(text string) *widget.Entry {
	e := widget.NewEntry()
	e.SetText(text)
	return e
}

// showLoginForm shows a login popup. At startup Cancel quits the app.
// onConnect gets the settings and a retry function that reopens the popup.
func (u *appUI) showLoginForm(title string, f *connForm, schemaLabel string, startup bool,
	onCancel func(), onConnect func(c ConnSettings, retry func())) {
	cancelText := "Cancel"
	if startup {
		cancelText = "Quit"
	}
	var d *dialog.FormDialog
	d = dialog.NewForm(title, "Connect", cancelText, f.items(schemaLabel), func(ok bool) {
		if !ok {
			if startup {
				u.a.Quit()
			} else if onCancel != nil {
				onCancel()
			}
			return
		}
		c := f.get()
		if c.Schema == "" {
			e := dialog.NewError(fmt.Errorf("enter a schema name"), u.w)
			e.SetOnClosed(func() { u.showLoginForm(title, f, schemaLabel, startup, onCancel, onConnect) })
			e.Show()
			return
		}
		onConnect(c, func() { u.showLoginForm(title, f, schemaLabel, startup, onCancel, onConnect) })
	}, u.w)
	f.pass.OnSubmitted = func(string) { d.Submit() }
	f.schema.OnSubmitted = func(string) { d.Submit() }
	d.Resize(fyne.NewSize(480, 420))
	d.Show()
	if f.pass.Text == "" {
		u.w.Canvas().Focus(f.pass)
	}
}

// busy shows a small "please wait" popup and returns a function that closes it.
func (u *appUI) busy(title, detail string) func() {
	d := dialog.NewCustomWithoutButtons(title,
		container.NewVBox(widget.NewLabel(detail), widget.NewProgressBarInfinite()), u.w)
	d.Show()
	return d.Hide
}

// ---------------------------------------------------------------- source

func (u *appUI) showSourceLogin(startup bool) {
	f := u.srcForm
	if f.schemaItem == nil {
		choose := widget.NewButton("Choose...", func() { u.chooseSchemas(f) })
		f.schemaItem = container.NewBorder(nil, nil, nil, choose, f.schema)
		f.schema.SetPlaceHolder("one schema, or several separated by commas")
	}
	u.showLoginForm("Source database", f, "Schema(s)", startup, nil, u.connectSource)
}

// chooseSchemas lists the schemas of the source database (with the login typed
// in the form) and lets the user tick one or more.
func (u *appUI) chooseSchemas(f *connForm) {
	c := f.get()
	done := u.busy("Reading schemas...", c.String())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		list, err := func() ([]SchemaInfo, error) {
			conn, err := connect(ctx, c)
			if err != nil {
				return nil, err
			}
			defer conn.Close(context.Background())
			return ListSchemas(ctx, conn)
		}()
		fyne.Do(func() {
			done()
			if err != nil {
				dialog.ShowError(fmt.Errorf("reading the schemas: %w", err), u.w)
				return
			}
			u.showSchemaPicker(f, list)
		})
	}()
}

func (u *appUI) showSchemaPicker(f *connForm, list []SchemaInfo) {
	selected := map[string]bool{}
	for _, s := range f.get().SchemaList() {
		selected[s] = true
	}
	checks := map[string]*widget.Check{}
	for _, si := range list {
		label := fmt.Sprintf("%s  (%d tables)", si.Name, si.Tables)
		if len(si.Links) > 0 {
			label += "  - foreign keys with " + strings.Join(si.Links, ", ")
		}
		name := si.Name
		ch := widget.NewCheck(label, func(on bool) { selected[name] = on })
		ch.SetChecked(selected[name])
		checks[name] = ch
	}
	// Schemas without tables are hidden unless asked for (a source without
	// tables has nothing to copy; EDB Postgres Advanced Server also lists its
	// Oracle-style packages and types, e.g. dbms_aq, as schemas). Ticked ones
	// always stay visible.
	box := container.NewVBox()
	hiddenLb := widget.NewLabel("")
	showEmpty := widget.NewCheck("Show schemas without tables", nil)
	fill := func() {
		box.Objects = nil
		hidden := 0
		for _, si := range list {
			if si.Tables == 0 && !showEmpty.Checked && !selected[si.Name] {
				hidden++
				continue
			}
			box.Add(checks[si.Name])
		}
		if hidden > 0 {
			hiddenLb.SetText(fmt.Sprintf("%d schemas without tables are not shown", hidden))
		} else {
			hiddenLb.SetText("")
		}
		box.Refresh()
	}
	showEmpty.OnChanged = func(bool) { fill() }
	fill()
	addLinked := widget.NewButton("Add linked schemas", func() {
		// every schema linked (directly or through others) to a ticked one
		for changed := true; changed; {
			changed = false
			for _, si := range list {
				if !selected[si.Name] {
					continue
				}
				for _, l := range si.Links {
					if !selected[l] {
						selected[l] = true
						checks[l].SetChecked(true)
						changed = true
					}
				}
			}
		}
		fill()
	})
	scroll := container.NewVScroll(box)
	scroll.SetMinSize(fyne.NewSize(560, 320))
	help := widget.NewLabel("Tick one schema, or several that belong together: foreign keys between\nthe ticked schemas are followed and recreated in the copy.")
	content := container.NewBorder(help, container.NewVBox(container.NewHBox(showEmpty, hiddenLb), addLinked), nil, nil, scroll)
	d := dialog.NewCustomConfirm("Choose schemas", "OK", "Cancel", content, func(ok bool) {
		if !ok {
			return
		}
		var names []string
		for _, si := range list {
			if selected[si.Name] {
				names = append(names, si.Name)
			}
		}
		f.schema.SetText(joinSchemas(names))
	}, u.w)
	d.Show()
}

func (u *appUI) connectSource(c ConnSettings, retry func()) {
	c.Schema = normalizeSchemas(c.Schema)
	u.log(fmt.Sprintf("Connecting to source %s, %s %s ...", c, schemaWord(c.Schema), c.Schema))
	done := u.busy("Connecting...", fmt.Sprintf("%s  %s %s", c, schemaWord(c.Schema), c.Schema))

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		info, checks, cat, err := func() (ServerInfo, Checks, *Catalog, error) {
			conn, err := connect(ctx, c)
			if err != nil {
				return ServerInfo{}, nil, nil, err
			}
			defer conn.Close(context.Background())
			info, checks, err := checkSource(ctx, conn, c)
			if err != nil || checks.HasError() {
				return info, checks, nil, err
			}
			cat, err := ReadCatalogs(ctx, conn, c.SchemaList(), func(s string) {
				fyne.Do(func() { u.status.SetText(s) })
			})
			return info, checks, cat, err
		}()

		fyne.Do(func() {
			done()
			u.status.SetText("Ready")
			if err == nil && checks.HasError() {
				err = fmt.Errorf("%s", checks.ProblemsFirst().String())
			}
			if err != nil {
				u.log("Source connection failed: " + err.Error())
				e := dialog.NewError(err, u.w)
				e.SetOnClosed(retry)
				e.Show()
				return
			}
			for _, ch := range checks {
				u.log("Source check: " + ch.Mark() + ch.Msg)
			}
			if w, fix := dataFolderWarning(u.data.Dir, u.data.Shared); w != "" {
				// 1.5.1: shown with the source checks (not logged again: the Log has it from the start)
				checks.add(CheckWarn, "%s\nTo close them (the command is also in the Log):\n%s", w, fix)
			}
			u.askSuperuser("source", c, info, retry, func() {
				u.srcForm.save(u.a.Preferences(), c)
				u.setSource(c, info, cat)
				u.showChecks("Source checks", checks, nil)
			})
		})
	}()
}

// ---------------------------------------------------------------- target

func (u *appUI) showTargetLogin() {
	if u.cat == nil {
		return
	}
	f := u.tgtForm
	// Default names follow the database typed in the form: in the source
	// database they must differ from the source, elsewhere they stay the same.
	// A name the user typed is never replaced.
	auto := func() {
		d := targetDefault(u.src, f.get())
		f.autoSchema = d
		f.schema.SetText(d)
	}
	isAuto := func() bool {
		t := strings.TrimSpace(f.schema.Text)
		return t == "" || t == f.autoSchema
	}
	if !f.watching {
		f.watching = true
		follow := func(string) {
			if u.cat != nil && isAuto() {
				auto()
			}
		}
		sslFollow := f.host.OnChanged // the SSL mode follows the host too
		f.port.OnChanged, f.db.OnChanged = follow, follow
		f.host.OnChanged = func(h string) {
			follow(h)
			if sslFollow != nil {
				sslFollow(h)
			}
		}
	}
	// Prefill: the current target, else the profile's target, else the last
	// server used with the default names.
	switch {
	case u.tgtOK:
		f.set(u.tgt)
	case u.prof != nil && u.prof.Target.IsSet():
		f.set(u.prof.Target)
	default:
		auto()
	}
	if n := len(splitSchemas(f.schema.Text)); n != len(u.src.SchemaList()) {
		auto() // empty, or made for another source
	}
	label := "Target schema"
	if len(u.src.SchemaList()) > 1 {
		label = "Target schemas"
		u.tgtForm.schema.SetPlaceHolder("one per source schema, same order: " + u.src.Schema)
	}
	u.showLoginForm("Target database", u.tgtForm, label, false,
		func() { u.buildAfterTarget = false }, u.connectTarget)
}

func (u *appUI) connectTarget(c ConnSettings, retry func()) {
	c.Schema = joinSchemas(c.SchemaList())
	for _, t := range c.SchemaList() {
		if len(t) > maxIdentLen {
			e := dialog.NewError(fmt.Errorf("target schema name %q is %d characters; PostgreSQL allows at most %d", t, len(t), maxIdentLen), u.w)
			e.SetOnClosed(retry)
			e.Show()
			return
		}
	}
	u.log(fmt.Sprintf("Checking target %s, %s %s ...", c, schemaWord(c.Schema), c.Schema))
	done := u.busy("Checking target...", fmt.Sprintf("%s → %s", c, c.Schema))
	src, srcInfo := u.src, u.srcInfo
	regDir := u.registryDir()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		info, st, checks, err := func() (ServerInfo, TargetState, Checks, error) {
			reg, err := loadTargetRegistry(regDir)
			if err != nil {
				return ServerInfo{}, TargetState{}, nil, fmt.Errorf("registered test targets: %w", err)
			}
			conn, err := connect(ctx, c)
			if err != nil {
				return ServerInfo{}, TargetState{}, nil, err
			}
			defer conn.Close(context.Background())
			return checkTarget(ctx, conn, c, src, srcInfo, reg)
		}()

		fyne.Do(func() {
			done()
			if err == nil && st.NameClash {
				// The same database as the source: offer names that differ.
				fixed := joinSchemas(fixNameClash(src.SchemaList(), c.SchemaList()))
				why := "The target is the source database"
				if st.MaybeSame {
					why = "Source and target cannot be told apart (the cluster cannot be identified)"
				}
				u.log("Target check: " + strings.ToLower(why[:1]) + why[1:] + "; schema names must differ from the source")
				dialog.ShowConfirm("Same database as the source",
					fmt.Sprintf("%s, so the target schema names must differ\nfrom the source schemas (%s).\n\nUse %s ?", why, src.Schema, fixed),
					func(ok bool) {
						if !ok {
							retry()
							return
						}
						u.tgtForm.schema.SetText(fixed)
						c2 := c
						c2.Schema = fixed
						u.connectTarget(c2, retry)
					}, u.w)
				return
			}
			if err == nil && checks.HasError() {
				err = fmt.Errorf("%s", checks.ProblemsFirst().String())
			}
			if err != nil {
				u.log("Target check failed: " + err.Error())
				e := dialog.NewError(err, u.w)
				e.SetOnClosed(retry)
				e.Show()
				return
			}
			for _, ch := range checks {
				u.log("Target check: " + ch.Mark() + ch.Msg)
			}
			u.askSuperuser("target", c, info, retry, func() {
				u.tgtForm.save(u.a.Preferences(), c)
				u.setTarget(c, info, st)
				var after func()
				if u.buildAfterTarget {
					u.buildAfterTarget = false
					after = u.onBuild
				}
				u.showChecks("Target checks", checks, after)
			})
		})
	}()
}

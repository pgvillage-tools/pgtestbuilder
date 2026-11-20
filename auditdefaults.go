package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// The packages ship the logo and the report template (audit/logo.png and
// audit/template.md of the build folder) in a folder "audit_default" next to the
// program (macOS: in the app's Resources). The first time a report is written
// to an audit folder, the files it does not have yet are copied there; a
// marker file remembers this, so a template or logo removed on purpose does
// not come back, and a changed one is never overwritten.

var auditDefaultFiles = []string{"logo.png", "template.md"}

const auditDefaultsMarker = ".pgtb_defaults_copied"

// shippedAuditDir finds the audit_default folder of the package ("" = none,
// e.g. when started with go run).
func shippedAuditDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	dir := filepath.Dir(exe)
	for _, d := range []string{
		filepath.Join(dir, "audit_default"),                                 // Windows, Linux folder
		filepath.Join(dir, "..", "Resources", "audit_default"),              // macOS app
		filepath.Join(dir, "..", "share", "pgTestBuilder", "audit_default"), // Linux install.sh
	} {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	return ""
}

// installAuditDefaults copies the shipped logo and template into dir, once.
// It returns notes for the log.
func installAuditDefaults(dir string) []string {
	src := shippedAuditDir()
	if src == "" {
		return nil
	}
	return installAuditDefaultsFrom(src, dir)
}

func installAuditDefaultsFrom(src, dir string) []string {
	marker := filepath.Join(dir, auditDefaultsMarker)
	if _, err := os.Stat(marker); err == nil {
		return nil // done before
	}
	var notes []string
	for _, name := range auditDefaultFiles {
		from, to := filepath.Join(src, name), filepath.Join(dir, name)
		if _, err := os.Stat(from); err != nil {
			continue // not in this package
		}
		if _, err := os.Stat(to); err == nil {
			continue // the folder has its own: never overwritten
		}
		if err := copyFile(from, to); err != nil {
			notes = append(notes, fmt.Sprintf("could not copy the default %s: %v", name, err))
			continue
		}
		notes = append(notes, fmt.Sprintf("copied the default %s from the package to %s", name, dir))
	}
	_ = writeDataFile(marker, []byte("pgTestBuilder copied the default logo and template here once.\n"+
		"Delete this file to get the package's versions of missing files again.\n"))
	return notes
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, dataFilePerm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(to)
		return err
	}
	return out.Close()
}

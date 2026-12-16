package main

import (
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"

	"fyne.io/fyne/v2/dialog"

	"pgTestBuilder/internal/mdhtml"
)

// The user manual is the documentation site (docs/ and the nav of mkdocs.yml), built
// into the program: Help › User manual writes it as HTML pages to a folder of this
// user and opens a page in the browser. So it is always there, from a package, from
// the stick or from go run, and always of this version; nothing comes from the
// internet. Every page also links to the same page on the site (latest version).

//go:embed docs
var docsFS embed.FS

//go:embed mkdocs.yml
var mkdocsYML []byte

// The pages the Help menu opens.
const (
	manualStart   = "index.md"
	manualMasking = "usage/masking.md"
	manualCLI     = "usage/cli.md"
)

// manualSite is the documentation in the program and the site it belongs to.
func manualSite() (fs.FS, mdhtml.Site, error) {
	site, err := mdhtml.ParseMkDocs(mkdocsYML)
	if err != nil {
		return nil, site, err
	}
	sub, err := fs.Sub(docsFS, "docs")
	return sub, site, err
}

var reNotInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// manualDir is where the pages are written: the cache folder of the user
// (macOS ~/Library/Caches, Windows %LocalAppData%, Linux ~/.cache), one folder per
// version, e.g. pgTestBuilder/manual-1.4.3.
func manualDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "pgTestBuilder", "manual-"+reNotInName.ReplaceAllString(version, "_")), nil
}

// writeManual writes the pages (every time: a dev build changes them) and gives the
// folder. When the cache folder cannot be used, a new temporary folder is used.
func writeManual() (string, error) {
	src, site, err := manualSite()
	if err != nil {
		return "", err
	}
	dir, err := manualDir()
	if err == nil {
		if err = os.MkdirAll(dir, 0o755); err == nil {
			if _, err = mdhtml.BuildSite(src, site, dir); err == nil {
				return dir, nil
			}
		}
	}
	tmp, terr := os.MkdirTemp("", "pgTestBuilder-manual-")
	if terr != nil {
		return "", fmt.Errorf("%v; temporary folder: %v", err, terr)
	}
	_, err = mdhtml.BuildSite(src, site, tmp)
	return tmp, err
}

// openManual opens a page of the user manual (a path in docs/, e.g. usage/cli.md)
// in the browser.
func (u *appUI) openManual(page string) {
	dir, err := writeManual()
	if err != nil {
		msg := "The user manual could not be written: " + err.Error()
		if _, site, serr := manualSite(); serr == nil && site.URL != "" {
			msg += "\n\nIt is also online: " + site.OnlineURL(page)
		}
		u.log(msg)
		dialog.ShowError(fmt.Errorf("%s", msg), u.w)
		return
	}
	u.openPath(filepath.Join(dir, filepath.FromSlash(mdhtml.HTMLPath(page))))
}

// onlineManual opens the documentation site (latest version) in the browser.
func (u *appUI) onlineManual() {
	_, site, err := manualSite()
	if err != nil || site.URL == "" {
		return
	}
	if l, err := url.Parse(site.OnlineURL(manualStart)); err == nil {
		_ = u.a.OpenURL(l)
	}
}

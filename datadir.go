package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// The data folder holds profiles/, policies/, locales/ and audit/. It is one
// shared folder per computer, so every user of the installation works with the
// same profiles, policy, locales and audit reports (no passwords are stored
// there; each user keeps his own .pgpass). In this order:
//
//  1. the folder the program is started from, when it already has profiles/
//     or policies/ (development, a USB stick, an installation from before 1.2.0);
//  2. the shared folder of the system: macOS /Users/Shared/pgTestBuilder,
//     Windows C:\ProgramData\pgTestBuilder, Linux /var/lib/pgTestBuilder
//     (created by the program; on Linux by install.sh run with sudo);
//  3. when that folder cannot be used: pgTestBuilder in the user's home folder,
//     with a warning.
//
// Write access for the users of the tool is the customer's responsibility (a
// group, ACLs): the program never changes the rights of existing files. New
// files and folders (1.5.0, DATA-003): in the shared folder group-only (folders
// 770, files 660), with umask 007 for the program itself (setSharedUmask, Linux
// and macOS), so logs, audit reports and profiles are readable by the group and
// not by other users of the computer; in a personal folder only the user (700,
// 600).

// dataShared: the data folder is the shared one (files asked group-writable).
var dataShared bool

type dataDirInfo struct {
	Dir     string
	Why     string // for the Log
	Warning string // "" = none
	Shared  bool
}

// sharedDataDir is the shared data folder of this system.
func sharedDataDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Users/Shared/pgTestBuilder"
	case "windows":
		pd := os.Getenv("ProgramData")
		if pd == "" {
			pd = `C:\ProgramData`
		}
		return filepath.Join(pd, "pgTestBuilder")
	}
	return "/var/lib/pgTestBuilder"
}

// findDataDir decides the data folder of a window session (see above).
func findDataDir() dataDirInfo {
	if wd, err := os.Getwd(); err == nil && wd != "/" {
		for _, sub := range []string{"profiles", "policies"} {
			if fi, err := os.Stat(filepath.Join(wd, sub)); err == nil && fi.IsDir() {
				return dataDirInfo{Dir: wd, Why: "the folder the program was started from, which has " + sub + "/"}
			}
		}
	}
	shared := sharedDataDir()
	err := ensureSharedDir(shared)
	if err == nil {
		info := dataDirInfo{Dir: shared, Why: "the shared data folder of this computer, for every user", Shared: true}
		if home, herr := os.UserHomeDir(); herr == nil {
			old := filepath.Join(home, "pgTestBuilder")
			if hasDataFolders(old) && !hasDataFolders(shared) {
				info.Warning = "an earlier version kept profiles and reports in " + old +
					": move its folders (profiles, policies, locales, audit) to " + shared + " to keep using them"
			}
		}
		return info
	}
	dir := "pgTestBuilder"
	if home, herr := os.UserHomeDir(); herr == nil {
		dir = filepath.Join(home, "pgTestBuilder")
	}
	warn := fmt.Sprintf("the shared data folder %s cannot be used (%v), so profiles and reports are not shared "+
		"with other users; an administrator creates it once and gives the users of pgTestBuilder write access "+
		"(e.g. a group)", shared, err)
	if runtime.GOOS == "linux" {
		warn += ", e.g. sudo mkdir -p " + shared + " && sudo chgrp pgtestbuilder " + shared + " && sudo chmod 2770 " + shared
	}
	return dataDirInfo{Dir: dir, Why: "pgTestBuilder in your home folder", Warning: warn}
}

// ensureSharedDir creates the shared folder when it does not exist yet (where
// the system allows it) and checks that this user can write in it.
func ensureSharedDir(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o770); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(dir, ".pgtb_write_test")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func hasDataFolders(dir string) bool {
	for _, sub := range []string{"profiles", "policies"} {
		if fi, err := os.Stat(filepath.Join(dir, sub)); err == nil && fi.IsDir() {
			return true
		}
	}
	return false
}

// isSharedDataDir: dir is (inside) the shared data folder (command line).
func isSharedDataDir(dir string) bool {
	a, err1 := filepath.Abs(dir)
	b, err2 := filepath.Abs(sharedDataDir())
	if err1 != nil || err2 != nil {
		return false
	}
	return a == b || strings.HasPrefix(a, b+string(filepath.Separator))
}

// dataSubfolders are the folders of the data folder (1.5.1: their rights are checked).
var dataSubfolders = []string{"profiles", "policies", "locales", "audit", "logs"}

// mkdirData creates a folder in the data folder (asked group-writable when shared).
func mkdirData(dir string) error {
	perm := os.FileMode(0o700)
	if dataShared {
		perm = 0o770
	}
	return os.MkdirAll(dir, perm)
}

// dataFilePerm: the rights a new file in the data folder is created with.
func dataFilePerm() os.FileMode {
	if dataShared {
		return 0o660
	}
	return 0o600
}

// writeDataFile writes a file in the data folder (asked group-writable when shared).
// A symbolic link is refused (DATA-004).
func writeDataFile(path string, b []byte) error {
	if err := notALink(path); err != nil {
		return err
	}
	return os.WriteFile(path, b, dataFilePerm())
}

// osUser is the name of the operating-system user running the program.
func osUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	for _, v := range []string{"USER", "USERNAME", "LOGNAME"} {
		if s := os.Getenv(v); s != "" {
			return s
		}
	}
	return "unknown"
}

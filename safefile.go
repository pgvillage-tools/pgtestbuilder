package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Safe file names (1.5.0, DATA-004). Every file the program names itself from
// data it does not control (a schema name, the OS user name) goes through
// safeFileName, and is written with safeJoin: profiles, audit reports (.json .txt
// .md .pdf), run logs, detailed and diagnostic logs. A quoted schema name such as
// "../../tmp/x" can then never put a file outside its folder.

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._+-]+`)

// windowsReserved: names Windows does not allow as a file name, with or
// without an extension (CON.txt is as bad as CON).
var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

const maxFileName = 150

// safeFileName keeps A-Z a-z 0-9 . _ + -; every other run of characters becomes
// one -. No leading dot, no "..", at most 150 characters, and a Windows reserved
// name gets a leading _. Safe names stay as they are.
func safeFileName(name string) string {
	s := unsafeFileChars.ReplaceAllString(name, "-")
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	s = strings.TrimLeft(s, ".")
	if strings.HasPrefix(s, "-") {
		// 1.5.1: a name starting with "-" is read as an option by ls, rm, etc.
		s = "_" + strings.TrimLeft(s, "-")
	}
	if len(s) > maxFileName {
		s = s[:maxFileName]
	}
	s = strings.TrimRight(s, ".") // Windows drops a trailing dot
	if s == "" {
		return "_"
	}
	stem := strings.ToUpper(s)
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	if windowsReserved[stem] {
		s = "_" + s
	}
	return s
}

// safeJoin gives dir + the safe form of name, and checks that the result lies
// inside dir and is not a symbolic link: the program never writes through a
// link in the data folder.
func safeJoin(dir, name string) (string, error) {
	p := filepath.Join(dir, safeFileName(name))
	if err := insideDir(dir, p); err != nil {
		return "", err
	}
	if err := notALink(p); err != nil {
		return "", err
	}
	return p, nil
}

// insideDir: p must lie in dir after cleaning.
func insideDir(dir, p string) error {
	d, err1 := filepath.Abs(dir)
	a, err2 := filepath.Abs(p)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("file %s: cannot check the folder", p)
	}
	if rel, err := filepath.Rel(d, a); err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("file %s lies outside the folder %s: not written", p, dir)
	}
	return nil
}

// notALink refuses an existing symbolic link (a missing file is fine).
func notALink(p string) error {
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("file %s is a symbolic link: not written (the program does not write through links in the data folder)", p)
	}
	return nil
}

//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// openToOthers (1.5.0, SEC-004) says why a profile or policy can be changed by
// users outside the group of the data folder: writable by everyone, or
// group-writable for another group than the folder's. "" = fine. The data
// folder is meant for one group of equal DBAs; this is a setup against that.
func openToOthers(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	mode := fi.Mode().Perm()
	if mode&0o002 != 0 {
		return fmt.Sprintf("writable by every user of the computer (%04o)", mode)
	}
	if mode&0o020 == 0 {
		return ""
	}
	st, ok1 := fi.Sys().(*syscall.Stat_t)
	di, err := os.Stat(filepath.Dir(filepath.Dir(path))) // the data folder (profiles/.., policies/..)
	if err != nil || !ok1 {
		return ""
	}
	dst, ok2 := di.Sys().(*syscall.Stat_t)
	if ok2 && st.Gid != dst.Gid {
		return fmt.Sprintf("group-writable for group %d, not the data folder's group %d", st.Gid, dst.Gid)
	}
	return ""
}

// dataFolderOpen (1.5.1) gives the data folder and its subfolders (profiles,
// policies, locales, audit, logs) that other users of the computer can use: in
// the shared folder anyone outside owner and group, in a personal folder anyone
// but the owner. Folders made before 1.5.0 kept wider rights (1.5.0 never
// changes existing rights). Each entry is "name (0755)".
func dataFolderOpen(dir string, shared bool) []string {
	others := os.FileMode(0o077)
	if shared {
		others = 0o007
	}
	var out []string
	for _, sub := range append([]string{""}, dataSubfolders...) {
		p := filepath.Join(dir, sub)
		fi, err := os.Lstat(p)
		if err != nil || !fi.IsDir() {
			continue
		}
		if m := fi.Mode().Perm(); m&others != 0 {
			name := sub
			if name == "" {
				name = filepath.Base(dir)
			}
			out = append(out, fmt.Sprintf("%s (%04o)", name, m))
		}
	}
	return out
}

// dataFolderWarning is the warning for dataFolderOpen ("" = fine), and the
// commands that close the folders (1.5.1: a line of their own, the whole line
// did not fit on the screen).
func dataFolderWarning(dir string, shared bool) (warning, fix string) {
	open := dataFolderOpen(dir, shared)
	if len(open) == 0 {
		return "", ""
	}
	d, f, who := "700", "600", "other users of this computer"
	if shared {
		d, f, who = "770", "660", "other users of this computer (outside the group)"
	}
	var subs []string // only the subfolders that exist (chmod stops at a missing one)
	for _, s := range dataSubfolders {
		if fi, err := os.Lstat(filepath.Join(dir, s)); err == nil && fi.IsDir() {
			subs = append(subs, s)
		}
	}
	fix = fmt.Sprintf("cd %q && chmod %s .", dir, d)
	if len(subs) > 0 {
		list := strings.Join(subs, " ")
		fix += fmt.Sprintf(" %s && find %s -type f -exec chmod %s {} +", list, list, f)
	}
	return fmt.Sprintf("Data folder %s: %s can be read by %s: audit reports, profiles and logs.",
		dir, strings.Join(open, ", "), who), fix
}

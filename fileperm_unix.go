//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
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

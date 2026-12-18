//go:build !windows

package main

import "syscall"

// setSharedUmask: in the shared data folder the program's own new files and
// folders are for the group only (1.5.0: umask 007), group-writable whatever
// umask the user logs in with (often 022) and not readable by other users of the
// computer. Only this process; existing files keep their rights.
func setSharedUmask() { syscall.Umask(0o007) }

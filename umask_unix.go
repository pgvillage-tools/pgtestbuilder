//go:build !windows

package main

import "syscall"

// setSharedUmask: in the shared data folder the program's own new files and
// folders must stay group-writable, whatever umask the user logs in with
// (often 022). Only this process; existing files keep their rights.
func setSharedUmask() { syscall.Umask(0o002) }

//go:build windows

package main

// setSharedUmask: Windows has no umask; the rights of C:\ProgramData\pgTestBuilder
// (inherited ACLs) decide.
func setSharedUmask() {}

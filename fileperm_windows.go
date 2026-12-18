package main

// openToOthers: on Windows the rights of C:\ProgramData\pgTestBuilder are set by
// the administrator (ACLs); not checked here.
func openToOthers(path string) string { return "" }

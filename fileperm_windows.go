package main

// openToOthers: on Windows the rights of C:\ProgramData\pgTestBuilder are set by
// the administrator (ACLs); not checked here.
func openToOthers(path string) string { return "" }

// dataFolderWarning: on Windows the rights of the data folder are ACLs set by
// the administrator; not checked here.
func dataFolderWarning(dir string, shared bool) (warning, fix string) { return "", "" }

// dataFolderOpen: not checked on Windows (see dataFolderWarning).
func dataFolderOpen(dir string, shared bool) []string { return nil }

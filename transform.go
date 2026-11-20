package main

// Transformer is the hook for changing data on its way to the target (data
// masking: Masker in mask.go). Rows are streamed from the source to the target, so both
// hooks work without holding a table in memory.
type Transformer interface {
	// ColumnExpr returns the SQL expression (run on the source) that produces the
	// value of a column; expr is the default, e.g. c."email". Use it for rules
	// that SQL can do, such as md5(c."email") or NULL.
	ColumnExpr(table, column, expr string) string

	// RowFilter may change each row (one line in COPY text format) on its way to
	// the target; nil means the rows of that table pass unchanged.
	RowFilter(table string) func(line []byte) []byte

	// FromExtra is added to the FROM clause of the copy query of a table, e.g. a
	// join with the masking key ("" = nothing).
	FromExtra(table string) string
}

// SessionSetup is implemented by transformers that need objects in the source
// session (temporary functions, the masking key) before the snapshot starts.
type SessionSetup interface {
	Active() bool
	SetupSQL() []string
	KeyCopy() (sql, data string)
}

// PassThrough copies all data unchanged (version 1).
type PassThrough struct{}

func (PassThrough) ColumnExpr(_, _, expr string) string       { return expr }
func (PassThrough) RowFilter(string) func(line []byte) []byte { return nil }
func (PassThrough) FromExtra(string) string                   { return "" }

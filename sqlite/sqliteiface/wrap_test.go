package sqliteiface

import "bnema.dev/purego-sqlite/sqlite"

var (
	_ DB     = conn{}
	_ Stmt   = stmt{}
	_ Rows   = (*sqlite.Rows)(nil)
	_ Result = (*sqlite.Result)(nil)
)

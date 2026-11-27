package sqliteiface

import (
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
)

var (
	_ DB     = conn{}
	_ Stmt   = stmt{}
	_ Rows   = (*sqlite.Rows)(nil)
	_ Result = (*sqlite.Result)(nil)
)

func TestWrapNil(t *testing.T) {
	if db := Wrap(nil); db != nil {
		t.Fatalf("Wrap(nil) = %#v, want nil", db)
	}
}

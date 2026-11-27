//go:build integration

package sqlite_test

import (
	"os"
	"os/exec"
	"testing"

	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestOpenMissingRequiredSymbol(t *testing.T) {
	const child = "PUREGO_SQLITE_TEST_MISSING_SYMBOL"
	if os.Getenv(child) == "1" {
		conn, err := sqlite.Open(":memory:")
		require.Nil(t, conn)
		require.EqualError(t, err, "sqlite: libsqlite3 lacks required symbol sqlite3_open")

		// Even after changing the path, Open returns the cached initialization error.
		t.Setenv("SQLITE_LIB_PATH", "")
		conn, again := sqlite.Open(":memory:")
		require.Nil(t, conn)
		require.True(t, again == err, "Open should return the cached initialization error")
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestOpenMissingRequiredSymbol$")
	cmd.Env = append(os.Environ(), child+"=1", "SQLITE_LIB_PATH=libc.so.6")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
}

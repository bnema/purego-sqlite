//go:build integration

package sqlite_test

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"bnema.dev/purego"
	"bnema.dev/purego-sqlite/sqlite"
	"github.com/stretchr/testify/require"
)

func TestOpenMissingRequiredSymbol(t *testing.T) {
	const child = "PUREGO_SQLITE_TEST_MISSING_SYMBOL"
	if os.Getenv(child) == "1" {
		conn, err := sqlite.Open(":memory:")
		require.Nil(t, conn)
		require.EqualError(t, err, "sqlite: libsqlite3 lacks required symbol sqlite3_open_v2")

		// Even after changing the path, Open returns the cached initialization error.
		t.Setenv("SQLITE_LIB_PATH", "")
		conn, again := sqlite.Open(":memory:")
		require.Nil(t, conn)
		require.True(t, again == err, "Open should return the cached initialization error")
		return
	}

	var lib string
	for _, candidate := range []string{"libc.so.6", "libm.so.6", "libdl.so.2"} {
		handle, err := purego.Dlopen(candidate, purego.RTLD_NOW)
		if err == nil {
			require.NoError(t, purego.Dlclose(handle))
			lib = candidate
			break
		}
	}
	if lib == "" {
		t.Skip("no non-SQLite library candidate could be loaded")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOpenMissingRequiredSymbol$")
	cmd.Env = append(os.Environ(), child+"=1", "SQLITE_LIB_PATH="+lib)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
}

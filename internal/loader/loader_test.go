package loader

import (
	"errors"
	"testing"

	"github.com/bnema/purego"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stubDlopen(t *testing.T, open func(string, int) (uintptr, error)) {
	t.Helper()
	original := dlopen
	dlopen = open
	t.Cleanup(func() { dlopen = original })
}

func TestOpen_DefaultUsesVersionedFallbackInOrder(t *testing.T) {
	t.Setenv("SQLITE_LIB_PATH", "")
	firstErr := errors.New("unversioned library is unavailable")
	var candidates []string
	stubDlopen(t, func(name string, flags int) (uintptr, error) {
		assert.Equal(t, purego.RTLD_NOW|purego.RTLD_GLOBAL, flags)
		candidates = append(candidates, name)
		if name == "libsqlite3.so" {
			return 0, firstErr
		}
		return 42, nil
	})

	handle, err := Open()

	require.NoError(t, err)
	assert.Equal(t, uintptr(42), handle)
	assert.Equal(t, []string{"libsqlite3.so", "libsqlite3.so.0"}, candidates)
}

func TestOpen_DefaultFailurePreservesCandidatesAndCauses(t *testing.T) {
	t.Setenv("SQLITE_LIB_PATH", "")
	firstErr := errors.New("unversioned library is unavailable")
	secondErr := errors.New("versioned library is unavailable")
	var candidates []string
	stubDlopen(t, func(name string, _ int) (uintptr, error) {
		candidates = append(candidates, name)
		switch name {
		case "libsqlite3.so":
			return 0, firstErr
		case "libsqlite3.so.0":
			return 0, secondErr
		default:
			t.Fatalf("unexpected candidate %q", name)
			return 0, nil
		}
	})

	_, err := Open()

	require.Error(t, err)
	assert.Equal(t, []string{"libsqlite3.so", "libsqlite3.so.0"}, candidates)
	assert.ErrorContains(t, err, "libsqlite3.so")
	assert.ErrorContains(t, err, "libsqlite3.so.0")
	assert.Less(t, indexOf(err.Error(), "libsqlite3.so"), indexOf(err.Error(), "libsqlite3.so.0"))
	assert.ErrorIs(t, err, firstErr)
	assert.ErrorIs(t, err, secondErr)
}

func TestOpen_EnvOverrideIsStrict(t *testing.T) {
	t.Setenv("SQLITE_LIB_PATH", "/custom/libsqlite3.so")
	overrideErr := errors.New("override is unavailable")
	var candidates []string
	stubDlopen(t, func(name string, _ int) (uintptr, error) {
		candidates = append(candidates, name)
		return 0, overrideErr
	})

	_, err := Open()

	require.Error(t, err)
	assert.Equal(t, []string{"/custom/libsqlite3.so"}, candidates)
	assert.ErrorContains(t, err, "/custom/libsqlite3.so")
	assert.ErrorIs(t, err, overrideErr)
}

func TestOpen_EnvOverrideValid(t *testing.T) {
	t.Setenv("SQLITE_LIB_PATH", "/custom/libsqlite3.so")
	stubDlopen(t, func(name string, _ int) (uintptr, error) {
		assert.Equal(t, "/custom/libsqlite3.so", name)
		return 42, nil
	})

	handle, err := Open()

	require.NoError(t, err)
	assert.Equal(t, uintptr(42), handle)
}

func indexOf(value, substring string) int {
	for i := range value {
		if len(value)-i >= len(substring) && value[i:i+len(substring)] == substring {
			return i
		}
	}
	return -1
}

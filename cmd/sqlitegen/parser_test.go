package main

import (
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"

	"bnema.dev/purego-sqlite/internal/bindgen/cparse"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseFunctions_Simple(t *testing.T) {
	input := []byte(`SQLITE_API int sqlite3_close(sqlite3*);`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 1)

	f := h.Functions[0]
	assert.Equal(t, "sqlite3_close", f.CName)
	assert.Equal(t, "Sqlite3Close", f.GoName)
	assert.Equal(t, "int", f.ReturnCType)
	assert.Equal(t, "int32", f.ReturnGoType)
	assert.False(t, f.IsVariadic)
	require.Len(t, f.Params, 1)
	assert.Equal(t, "unsafe.Pointer", f.Params[0].GoType)
}

func TestParseFunctions_MultiParam(t *testing.T) {
	input := []byte(`SQLITE_API int sqlite3_open_v2(
  const char *filename,
  sqlite3 **ppDb,
  int flags,
  const char *zVfs
);`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 1)

	f := h.Functions[0]
	assert.Equal(t, "sqlite3_open_v2", f.CName)
	assert.Equal(t, "Sqlite3OpenV2", f.GoName)
	assert.Equal(t, "int", f.ReturnCType)
	assert.Equal(t, "int32", f.ReturnGoType)
	require.Len(t, f.Params, 4)
	assert.Equal(t, "string", f.Params[0].GoType)
	assert.Equal(t, "filename", f.Params[0].CName)
	assert.Equal(t, "unsafe.Pointer", f.Params[1].GoType)
	assert.Equal(t, "int32", f.Params[2].GoType)
	assert.Equal(t, "string", f.Params[3].GoType)
}

func TestParseFunctions_Variadic(t *testing.T) {
	input := []byte(`SQLITE_API int sqlite3_config(int, ...);`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 1)

	f := h.Functions[0]
	assert.Equal(t, "sqlite3_config", f.CName)
	assert.True(t, f.IsVariadic)
}

func TestParseDefines(t *testing.T) {
	input := []byte(`
#define SQLITE_OK           0
#define SQLITE_ERROR        1
#define SQLITE_OPEN_READONLY 0x00000001
#define SQLITE_VERSION      "3.52.0"
`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Defines, 4)

	assert.Equal(t, "SQLITE_OK", h.Defines[0].CName)
	assert.Equal(t, "0", h.Defines[0].Value)
	assert.Equal(t, "SQLITE_ERROR", h.Defines[1].CName)
	assert.Equal(t, "1", h.Defines[1].Value)
	assert.Equal(t, "SQLITE_OPEN_READONLY", h.Defines[2].CName)
	assert.Equal(t, "0x00000001", h.Defines[2].Value)
	assert.Equal(t, "SQLITE_VERSION", h.Defines[3].CName)
	assert.Equal(t, `"3.52.0"`, h.Defines[3].Value)
}

func TestParseFunctions_VoidReturn(t *testing.T) {
	input := []byte(`SQLITE_API void sqlite3_free(void*);`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 1)

	f := h.Functions[0]
	assert.Equal(t, "void", f.ReturnCType)
	assert.Equal(t, "", f.ReturnGoType)
}

func TestParseFunctions_CallbackParam(t *testing.T) {
	input := []byte(`SQLITE_API int sqlite3_exec(sqlite3*, const char *sql, int (*callback)(void*,int,char**,char**), void *, char **errmsg);`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 1)

	f := h.Functions[0]
	assert.Equal(t, "sqlite3_exec", f.CName)
	require.Len(t, f.Params, 5)
	// callback param should be unsafe.Pointer
	assert.Equal(t, "unsafe.Pointer", f.Params[2].GoType)
}

func TestParseRealHeader(t *testing.T) {
	h, err := cparse.ParseFile("sqlite3.h", parseConfig)
	require.NoError(t, err)

	t.Logf("Functions: %d", len(h.Functions))
	t.Logf("Defines:   %d", len(h.Defines))

	assert.GreaterOrEqual(t, len(h.Functions), 300, "expected 300+ functions")
	assert.GreaterOrEqual(t, len(h.Defines), 100, "expected 100+ defines")

	// Spot-check sqlite3_open_v2
	var openV2 *cmodel.Function
	for i := range h.Functions {
		if h.Functions[i].CName == "sqlite3_open_v2" {
			f := h.Functions[i]
			openV2 = &f
			break
		}
	}
	require.NotNil(t, openV2, "sqlite3_open_v2 not found")
	assert.Equal(t, "Sqlite3OpenV2", openV2.GoName)
	assert.Equal(t, "int", openV2.ReturnCType)
	assert.Equal(t, "int32", openV2.ReturnGoType)
	assert.Len(t, openV2.Params, 4)
	assert.False(t, openV2.IsVariadic)
}

func TestParseFunctions_DoubleParams(t *testing.T) {
	input := []byte(`
SQLITE_API int sqlite3_bind_double(sqlite3_stmt*, int, double);
SQLITE_API void sqlite3_test_double(double value);
`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 2)
	require.Len(t, h.Functions[0].Params, 3)
	require.Len(t, h.Functions[1].Params, 1)

	unnamed := h.Functions[0].Params[2]
	assert.Empty(t, unnamed.CName)
	assert.Equal(t, "double", unnamed.CType)
	assert.Equal(t, "float64", unnamed.GoType)

	named := h.Functions[1].Params[0]
	assert.Equal(t, "value", named.CName)
	assert.Equal(t, "double", named.CType)
	assert.Equal(t, "float64", named.GoType)
}

func TestUnnamedTypes(t *testing.T) {
	for _, tc := range []struct{ c, goType string }{
		{"int", "int32"}, {"unsigned int", "uint32"}, {"size_t", "uintptr"},
		{"sqlite3_int64", "int64"}, {"sqlite_int64", "int64"},
		{"sqlite3_uint64", "uint64"}, {"sqlite_uint64", "uint64"},
		{"sqlite3_int64*", "*int64"}, {"sqlite3_int64 *", "*int64"},
		{"int*", "*int32"}, {"int *", "*int32"},
	} {
		t.Run(tc.c, func(t *testing.T) {
			h := cparse.Parse([]byte("SQLITE_API int sqlite3_test("+tc.c+");"), parseConfig)
			require.Len(t, h.Functions, 1)
			require.Len(t, h.Functions[0].Params, 1)
			p := h.Functions[0].Params[0]
			assert.Empty(t, p.CName)
			assert.Equal(t, tc.goType, p.GoType)
		})
	}
}

func TestVendoredHeaderMetadata(t *testing.T) {
	h := cparse.Parse(defaultHeader, parseConfig)
	var deprecated, experimental int
	for _, fn := range h.Functions {
		if fn.Deprecated {
			deprecated++
		}
		if fn.Experimental {
			experimental++
		}
	}
	assert.Equal(t, 9, deprecated)
	assert.Zero(t, experimental)
	require.Equal(t, []cparse.Diagnostic{
		{Line: 188, Text: "SQLITE_API SQLITE_EXTERN const char sqlite3_version[];", Reason: "exported variable (unsupported)"},
		{Line: 6922, Text: "SQLITE_API SQLITE_EXTERN char *sqlite3_temp_directory;", Reason: "exported variable (unsupported)"},
		{Line: 6959, Text: "SQLITE_API SQLITE_EXTERN char *sqlite3_data_directory;", Reason: "exported variable (unsupported)"},
	}, h.Unsupported)

	var aliases, callbacks []string
	for _, td := range h.Typedefs {
		switch td.Kind {
		case cmodel.TypedefAlias:
			aliases = append(aliases, td.Name)
		case cmodel.TypedefFuncPtr:
			callbacks = append(callbacks, td.Name)
		}
	}
	assert.Equal(t, []string{"sqlite_int64", "sqlite_uint64", "sqlite_uint64", "sqlite_int64", "sqlite_uint64", "sqlite_int64", "sqlite_uint64", "sqlite3_int64", "sqlite3_uint64", "sqlite3_filename", "sqlite3_rtree_dbl", "sqlite3_rtree_dbl"}, aliases)
	assert.Equal(t, []string{"sqlite3_callback", "sqlite3_syscall_ptr", "sqlite3_destructor_type", "fts5_extension_function"}, callbacks)
}

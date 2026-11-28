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
	assert.Equal(t, "int", f.ReturnCType)
	assert.False(t, f.IsVariadic)
	require.Len(t, f.Params, 1)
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
	assert.Equal(t, "int", f.ReturnCType)
	require.Len(t, f.Params, 4)
	assert.Equal(t, "filename", f.Params[0].CName)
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
}

func TestParseFunctions_CallbackParam(t *testing.T) {
	input := []byte(`SQLITE_API int sqlite3_exec(sqlite3*, const char *sql, int (*callback)(void*,int,char**,char**), void *, char **errmsg);`)
	h := cparse.Parse(input, parseConfig)
	require.Len(t, h.Functions, 1)

	f := h.Functions[0]
	assert.Equal(t, "sqlite3_exec", f.CName)
	require.Len(t, f.Params, 5)
	// callback param should be unsafe.Pointer
}

func TestParseRealHeader(t *testing.T) {
	h, err := cparse.ParseFile("sqlite3.h", parseConfig)
	require.NoError(t, err)

	t.Logf("Functions: %d", len(h.Functions))
	t.Logf("Defines:   %d", len(h.Defines))

	assert.Len(t, h.Functions, 367)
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
	assert.Equal(t, "int", openV2.ReturnCType)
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

	named := h.Functions[1].Params[0]
	assert.Equal(t, "value", named.CName)
	assert.Equal(t, "double", named.CType)
}

func TestUnnamedTypes(t *testing.T) {
	for _, spelling := range []string{
		"int", "unsigned int", "size_t", "sqlite3_int64", "sqlite_int64", "sqlite3_uint64", "sqlite_uint64", "sqlite3_int64*", "sqlite3_int64 *", "int*", "int *",
	} {
		t.Run(spelling, func(t *testing.T) {
			h := cparse.Parse([]byte("SQLITE_API int sqlite3_test("+spelling+");"), parseConfig)
			require.Len(t, h.Functions, 1)
			require.Len(t, h.Functions[0].Params, 1)
			p := h.Functions[0].Params[0]
			assert.Empty(t, p.CName)
			assert.True(t, p.Unnamed)
			assert.Equal(t, spelling, p.CType)
		})
	}
}

func TestVendoredHeaderMetadata(t *testing.T) {
	h := cparse.Parse(defaultHeader, parseConfig)
	require.Len(t, h.Functions, 367)
	var deprecated, experimental int
	var variadics []string
	for _, fn := range h.Functions {
		if fn.IsVariadic {
			variadics = append(variadics, fn.CName)
		}
		if fn.Deprecated {
			deprecated++
		}
		if fn.Experimental {
			experimental++
		}
	}
	assert.ElementsMatch(t, []string{"sqlite3_config", "sqlite3_db_config", "sqlite3_mprintf", "sqlite3_snprintf", "sqlite3_test_control", "sqlite3_str_appendf", "sqlite3_log", "sqlite3_vtab_config"}, variadics)
	assert.Equal(t, 9, deprecated)
	assert.Zero(t, experimental)
	require.Equal(t, []cparse.Diagnostic{
		{CName: "sqlite3_version", Line: 188, Text: "SQLITE_API SQLITE_EXTERN const char sqlite3_version[];", Reason: "exported variable (unsupported)"},
		{CName: "sqlite3_temp_directory", Line: 6922, Text: "SQLITE_API SQLITE_EXTERN char *sqlite3_temp_directory;", Reason: "exported variable (unsupported)"},
		{CName: "sqlite3_data_directory", Line: 6959, Text: "SQLITE_API SQLITE_EXTERN char *sqlite3_data_directory;", Reason: "exported variable (unsupported)"},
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

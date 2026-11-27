package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/classify"
	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
)

func TestGenerateWrappers(t *testing.T) {
	h := cparse.Parse([]byte(`
typedef struct foo foo;
typedef struct foo_item foo_item;
FOO_API int foo_timeout(foo*, int ms);
FOO_API int foo_count(foo*);
FOO_API int foo_dirty(foo*);
FOO_API long long foo_total(foo*, long long base);
FOO_API void foo_reset(foo*);
FOO_API int foo_version(void);
FOO_API int foo_init(void);
FOO_API const char *foo_name(foo*);
FOO_API int foo_item_size(foo_item*);
`), cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`})
	spec := classify.Spec{
		Handles: []classify.Handle{
			{CType: "foo", GoType: "DB", StripPrefixes: []string{"foo_"}, ErrSource: classify.Self},
			{CType: "foo_item", GoType: "Item", StripPrefixes: []string{"foo_item_"}, ErrSource: classify.Parent},
		},
		IntReturns: []classify.IntReturnRule{
			{Pattern: "foo_dirty", Kind: classify.Bool},
			{Pattern: "foo_count", Kind: classify.Value},
			{Pattern: "foo_version", Kind: classify.Value},
			{Pattern: "foo_item_size", Kind: classify.Value},
			{Pattern: "foo_*", Kind: classify.RC},
		},
		StripPrefixes: []string{"foo_"},
	}
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := classify.Classify(h.Functions, defs, spec)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		GeneratorName: "foogen",
		CTypes:        map[string]string{"int": "int32", "long long": "int64", "const char*": "string"},
	}
	w := Wrappers{
		PackageName: "foo", CAPIImportPath: "example.org/foo/internal/foocapi",
		FuncsPath:   "foo/funcs_gen.go",
		Receivers:   []WrapperReceiver{{GoType: "DB", Var: "db", Path: "foo/db_gen.go"}},
		PublicTypes: map[string]string{"int": "int", "long long": "int64"},
		SuccessCode: "FOO_OK",
		Helpers: WrapperHelpers{Handle: "handle", LastError: "lastError", StaticError: "staticError",
			Load: "load", NotAvailable: "notAvailable", Int32: "toInt32", Clamp: "clamp", RangeError: "rangeError"},
	}
	root := t.TempDir()
	pending, err := GenerateWrappers(root, h.Header, cfg, bindings, w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"foo_name": "pending-marshal:borrowedStrRet", "foo_item_size": "pending-receiver:Item"}; len(pending) != len(want) || pending["foo_name"] != want["foo_name"] || pending["foo_item_size"] != want["foo_item_size"] {
		t.Fatalf("pending = %v, want %v", pending, want)
	}
	db, err := os.ReadFile(filepath.Join(root, "foo/db_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	funcs, err := os.ReadFile(filepath.Join(root, "foo/funcs_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`import "example.org/foo/internal/foocapi"`,
		"// Timeout calls foo_timeout.\nfunc (db *DB) Timeout(ms int) error {",
		"cArg1, cOK := toInt32(ms)",
		`return rangeError("ms")`,
		"if cRC := foocapi.FooTimeout(cHandle, cArg1); cRC != foocapi.FOO_OK {\n\t\treturn db.lastError(cRC)",
		`return notAvailable("foo_timeout")`,
		"func (db *DB) Count() int {",
		"return int(foocapi.FooCount(cHandle))",
		"func (db *DB) Dirty() bool {",
		"return foocapi.FooDirty(cHandle) != 0",
		"func (db *DB) Total(base int64) int64 {\n\tcHandle, cErr := db.handle()\n\tif cErr != nil {\n\t\treturn 0\n\t}",
		"return foocapi.FooTotal(cHandle, base)",
		"func (db *DB) Reset() {",
		"\tfoocapi.FooReset(cHandle)\n}",
	} {
		if !strings.Contains(string(db), want) {
			t.Errorf("db wrappers missing %q:\n%s", want, db)
		}
	}
	for _, want := range []string{
		"func Version() int {\n\tif cErr := load(); cErr != nil {\n\t\tpanic(cErr)\n\t}",
		`panic(notAvailable("foo_version"))`,
		"func Init() error {",
		"return staticError(cRC)",
	} {
		if !strings.Contains(string(funcs), want) {
			t.Errorf("funcs wrappers missing %q:\n%s", want, funcs)
		}
	}
	if !isValidGo(string(db)) || !isValidGo(string(funcs)) {
		t.Error("generated wrappers are not gofmt-clean Go")
	}
}

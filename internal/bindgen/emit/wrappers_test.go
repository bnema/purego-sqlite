package emit

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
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
FOO_API int foo_find(foo*, const char *key, const char *schema);
FOO_API char *foo_dump(foo*);
FOO_API int foo_load(foo*, const char *path, char **errmsg);
#define FOO_OK 0
FOO_API int foo_item_size(foo_item*);
`), cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`, DefineNamePattern: `FOO_\w+`})
	spec := classify.Spec{
		Handles: []classify.Handle{
			{CType: "foo", GoType: "DB", StripPrefixes: []string{"foo_"}},
			{CType: "foo_item", GoType: "Item", StripPrefixes: []string{"foo_item_"}},
		},
		IntReturns: []classify.IntReturnRule{
			{Pattern: "foo_dirty", Kind: classify.Bool},
			{Pattern: "foo_count", Kind: classify.Value},
			{Pattern: "foo_version", Kind: classify.Value},
			{Pattern: "foo_item_size", Kind: classify.Value},
			{Pattern: "foo_find", Kind: classify.Value},
			{Pattern: "foo_timeout", Kind: classify.RC},
			{Pattern: "foo_init", Kind: classify.RC},
			{Pattern: "foo_load", Kind: classify.RC},
		},
		Annotations: map[string]classify.Annotation{
			"foo_find": {Nullable: []int{2}, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}, 2: {Kind: classify.StrIn}}},
			"foo_name": {OwnedReturn: classify.Borrowed},
			"foo_load": {RunsCallbacks: true, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}, 2: {Kind: classify.ErrmsgOut}}},
			"foo_dump": {OwnedReturn: classify.Free},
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
		GeneratorName:  "foogen",
		CTypes:         map[string]string{"int": "int32", "long long": "int64", "const char*": "string"},
		ReturnTypes:    map[string]string{"char*": "*byte"},
		ParamOverrides: map[string]map[int]ParamOverride{"foo_find": {2: {From: "const char*", To: "*byte"}}},
	}
	w := Wrappers{
		PackageName: "foo", CAPIImportPath: "example.org/foo/internal/foocapi",
		FuncsPath:   "foo/funcs_gen.go",
		Receivers:   []WrapperReceiver{{GoType: "DB", Var: "db", Path: "foo/db_gen.go"}},
		PublicTypes: map[string]string{"int": "int", "long long": "int64"},
		SuccessCode: "FOO_OK",
		Helpers: WrapperHelpers{Handle: "handle", LastError: "lastError", StaticError: "staticError",
			Load: "load", NotAvailable: "notAvailable", Int32: "toInt32", Clamp: "clamp", RangeError: "rangeError",
			Nullable: "cstr", PtrString: "gostr", AddrString: "gostrAddr", OwnedString: "owned", Errmsg: "withMsg"},
	}
	// A call that can run callbacks needs the receiver's callback helper.
	if _, err := GenerateWrappers(t.TempDir(), h.Header, cfg, bindings, w, nil); err == nil || !strings.Contains(err.Error(), "Callback helper") {
		t.Fatalf("expected missing callback helper error, got %v", err)
	}
	w.Helpers.Callback = "withCB"
	root := t.TempDir()
	pending, err := GenerateWrappers(root, h.Header, cfg, bindings, w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"foo_item_size": "pending-receiver:Item"}; len(pending) != len(want) || pending["foo_item_size"] != want["foo_item_size"] {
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
		"// Timeout calls foo_timeout.\nfunc (db *DB) Timeout(ms int) error {",
		"cArg1, cOK := toInt32(ms)",
		`return rangeError("ms")`,
		"cRC := foocapi.FooTimeout(cHandle, cArg1)\n\tif cRC != foocapi.FOO_OK {\n\t\treturn db.lastError(cRC)",
		`return notAvailable("foo_timeout")`,
		"func (db *DB) Count() int {",
		"cRet := foocapi.FooCount(cHandle)\n\treturn int(cRet)",
		"func (db *DB) Dirty() bool {",
		"cRet := foocapi.FooDirty(cHandle)\n\treturn cRet != 0",
		"func (db *DB) Total(base int64) int64 {\n\tcHandle, cErr := db.handle()\n\tif cErr != nil {\n\t\treturn 0\n\t}",
		"cRet := foocapi.FooTotal(cHandle, base)\n\treturn cRet",
		"func (db *DB) Reset() {",
		"\tfoocapi.FooReset(cHandle)\n}",
		"func (db *DB) Name() string {\n\tcHandle, cErr := db.handle()\n\tif cErr != nil {\n\t\treturn \"\"\n\t}",
		"cRet := foocapi.FooName(cHandle)\n\treturn cRet",
		"// Find calls foo_find. An empty schema passes NULL.\nfunc (db *DB) Find(key string, schema string) int {",
		"cArg2 := cstr(schema)\n\tcRet := foocapi.FooFind(cHandle, key, cArg2)\n\truntime.KeepAlive(cArg2)\n\treturn int(cRet)",
		"return owned(cRet)",
		"func (db *DB) Load(path string) error {",
		"var cArg2 *byte\n\tcRC := foocapi.FooLoad(cHandle, path, unsafe.Pointer(&cArg2))",
		"return db.withCB(withMsg(db.lastError(cRC), cArg2))\n\t}\n\treturn db.withCB(withMsg(nil, cArg2))",
		"import (\n\t\"runtime\"\n\t\"unsafe\"\n\n\t\"example.org/foo/internal/foocapi\"\n)",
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

func TestGenerateWrappersBuffersAndResults(t *testing.T) {
	h := cparse.Parse([]byte(`
typedef struct foo foo;
typedef struct foo_item foo_item;
typedef unsigned long long foo_u64;
FOO_API int foo_put(foo*, const void *data, int n, void(*)(void*));
#define FOO_OK 0
#define FOO_DONE 101
FOO_API int foo_put64(foo*, const void *data, foo_u64 n, void(*)(void*));
FOO_API int foo_get(foo*, void *buf, int n, int offset);
FOO_API int foo_stat(foo*, int op, int *pCur, long long *pHigh);
FOO_API int foo_item_open(foo*, const char *name, foo_item **ppItem);
FOO_API int foo_item_close(foo_item*);
FOO_API int foo_item_step(foo_item*, int n);
`), cparse.Config{APIMacro: "FOO_API", FunctionNamePattern: `foo_\w+`, DefineNamePattern: `FOO_\w+`})
	spec := classify.Spec{
		Handles: []classify.Handle{
			{CType: "foo", GoType: "DB", StripPrefixes: []string{"foo_"}},
			{CType: "foo_item", GoType: "Item", StripPrefixes: []string{"foo_item_"}},
		},
		IntReturns: []classify.IntReturnRule{{Pattern: "foo_get", Kind: classify.RC}, {Pattern: "foo_item_close", Kind: classify.RC}, {Pattern: "foo_item_open", Kind: classify.RC}, {Pattern: "foo_item_step", Kind: classify.RC}, {Pattern: "foo_put", Kind: classify.RC}, {Pattern: "foo_put64", Kind: classify.RC}, {Pattern: "foo_stat", Kind: classify.RC}},
		Annotations: map[string]classify.Annotation{
			"foo_item_step": {DoneCodes: []string{"FOO_DONE"}, RunsCallbacks: true},
			"foo_put":       {Params: map[int]classify.ParamClaim{1: {Kind: classify.BytesIn, Length: 2, Transient: true}}},
			"foo_put64":     {Params: map[int]classify.ParamClaim{1: {Kind: classify.BytesIn, Length: 2, Transient: true}}},
			"foo_get":       {RunsCallbacks: true, Params: map[int]classify.ParamClaim{1: {Kind: classify.BytesOut, Length: 2}}},
			"foo_stat":      {Params: map[int]classify.ParamClaim{2: {Kind: classify.OutScalar}, 3: {Kind: classify.OutScalar}}},
			"foo_item_open": {RunsCallbacks: true, Params: map[int]classify.ParamClaim{1: {Kind: classify.StrIn}, 2: {Kind: classify.OutHandle}}},
		},
	}
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := classify.Classify(h.Functions, defs, spec)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{GeneratorName: "foogen", CTypes: map[string]string{
		"int": "int32", "long long": "int64", "unsigned long long": "uint64", "int*": "*int32", "long long*": "*int64", "const char*": "string",
	}}
	w := Wrappers{
		PackageName: "foo", CAPIImportPath: "example.org/foo/internal/foocapi", FuncsPath: "foo/funcs_gen.go",
		Receivers: []WrapperReceiver{
			{GoType: "DB", Var: "db", Path: "foo/db_gen.go"},
			{GoType: "Item", Var: "it", Path: "foo/item_gen.go", Construct: "newItem(%[1]s, %[2]s)", Dtor: "FooItemClose"},
		},
		PublicTypes: map[string]string{"int": "int", "long long": "int64"},
		SuccessCode: "FOO_OK",
		Helpers: WrapperHelpers{Handle: "handle", LastError: "lastError", StaticError: "staticError", Load: "load",
			NotAvailable: "notAvailable", Int32: "toInt32", Clamp: "clamp", RangeError: "rangeError",
			Transient: "transient", BytesPtr: "bytesPtr", Uint64: "toUint64", Callback: "withCB"},
	}
	root := t.TempDir()
	pending, err := GenerateWrappers(root, h.Header, cfg, bindings, w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending: %v", pending)
	}
	db, _ := os.ReadFile(filepath.Join(root, "foo/db_gen.go"))
	item, _ := os.ReadFile(filepath.Join(root, "foo/item_gen.go"))
	for _, want := range []string{
		"func (db *DB) Put(data []byte) error {",
		"cArg1 := bytesPtr(data)\n\tcArg2, cOK := toInt32(len(data))\n\tif !cOK {\n\t\treturn rangeError(\"data\")",
		"foocapi.FooPut(cHandle, cArg1, cArg2, transient)\n\truntime.KeepAlive(data)",
		"cArg2, cOK := toUint64(len(data))",
		"func (db *DB) Get(buf []byte, offset int) error {",
		"func (db *DB) Stat(op int) (cur int, high int64, err error) {",
		"return 0, 0, cErr",
		"var cArg2 int32\n\tvar cArg3 int64\n\tcRC := foocapi.FooStat(cHandle, cArg1, &cArg2, &cArg3)",
		"return 0, 0, db.lastError(cRC)\n\t}\n\treturn int(cArg2), cArg3, nil",
		"if foocapi.FooItemClose == nil {\n\t\treturn nil, notAvailable(\"foo_item_close\")\n\t}\n\tvar cArg2 unsafe.Pointer",
		"func (db *DB) ItemOpen(name string) (*Item, error) {",
		"var cArg2 unsafe.Pointer\n\tcRC := foocapi.FooItemOpen(cHandle, name, unsafe.Pointer(&cArg2))",
		// Callback errors wrap the native error after the destructor ran.
		"cErr := db.lastError(cRC)\n\t\tif cArg2 != nil && foocapi.FooItemClose != nil {\n\t\t\tfoocapi.FooItemClose(cArg2)\n\t\t}\n\t\treturn nil, db.withCB(cErr)",
		"if cErr := db.withCB(nil); cErr != nil {\n\t\tif foocapi.FooItemClose != nil {\n\t\t\tfoocapi.FooItemClose(cArg2)\n\t\t}\n\t\t// The destructor can run callbacks too.\n\t\treturn nil, db.withCB(cErr)\n\t}\n\treturn newItem(cArg2, db), nil",
		"if cRC != foocapi.FOO_OK {\n\t\treturn db.withCB(db.lastError(cRC))\n\t}\n\treturn db.withCB(nil)",
	} {
		if !strings.Contains(string(db), want) {
			t.Errorf("db wrappers missing %q:\n%s", want, db)
		}
	}
	for _, want := range []string{
		"func (it *Item) Step(n int) (done bool, err error) {",
		"switch cRC {\n\tcase foocapi.FOO_OK:\n\t\treturn false, it.withCB(nil)\n\tcase foocapi.FOO_DONE:\n\t\treturn true, it.withCB(nil)\n\t}\n\treturn false, it.withCB(it.lastError(cRC))",
	} {
		if !strings.Contains(string(item), want) {
			t.Errorf("item wrappers missing %q:\n%s", want, item)
		}
	}
	if !isValidGo(string(db)) || !isValidGo(string(item)) {
		t.Error("generated wrappers are not gofmt-clean Go")
	}
}

type fixtureImporter struct {
	types.Importer
	raw *types.Package
}

func (i fixtureImporter) Import(path string) (*types.Package, error) {
	if path == i.raw.Path() {
		return i.raw, nil
	}
	return i.Importer.Import(path)
}

func TestWrapperShadowingTypeChecks(t *testing.T) {
	cfg, pc := safetyConfig()
	pc.DefineNamePattern = `FOO_\w+`
	h := cparse.Parse([]byte("#define FOO_OK 0\nFOO_API int foo_put(const void *len,int n);"), pc)
	bindings, err := classify.Classify(h.Functions, nil, classify.Spec{Annotations: map[string]classify.Annotation{"foo_put": {Return: classify.RC, Params: map[int]classify.ParamClaim{0: {Kind: classify.BytesIn, Length: 1}}}}, StripPrefixes: []string{"foo_"}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanRaw(h.Header, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := Outputs{}
	pending, err := plan.RenderWrappers(out, bindings, Wrappers{PackageName: "foo", CAPIImportPath: "example.org/raw", FuncsPath: "foo.go", SuccessCode: "FOO_OK", Helpers: WrapperHelpers{Load: "load", StaticError: "staticError", NotAvailable: "notAvailable", BytesPtr: "bytesPtr", Int32: "toInt32", RangeError: "rangeError"}}, nil)
	if err != nil || len(pending) > 0 {
		t.Fatalf("%v: %v", err, pending)
	}
	if !strings.Contains(out["foo.go"], "Put(len1 []byte)") {
		t.Fatal(out["foo.go"])
	}
	fs := token.NewFileSet()
	parse := func(src string) *ast.File {
		f, err := parser.ParseFile(fs, "fixture.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	check := types.Config{Importer: importer.Default()}
	raw, err := check.Check("example.org/raw", fs, []*ast.File{parse(`package raw; import "unsafe"; const FOO_OK=0; var FooPut func(unsafe.Pointer,int32) int32`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	check.Importer = fixtureImporter{check.Importer, raw}
	_, err = check.Check("example.org/foo", fs, []*ast.File{parse(out["foo.go"]), parse(`package foo; import "unsafe"; func load() error{return nil}; func staticError(int32)error{return nil}; func notAvailable(string)error{return nil};func bytesPtr([]byte)unsafe.Pointer{return nil};func toInt32(int)(int32,bool){return 0,true};func rangeError(string)error{return nil}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Overrides = []cmodel.Override{{Name: "foo_put", Skip: true}}
	plan, err = PlanRaw(h.Header, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = plan.RenderWrappers(Outputs{}, bindings, Wrappers{CAPIImportPath: "example.org/raw", FuncsPath: "foo.go"}, nil); err == nil || !strings.Contains(err.Error(), "no lowered raw symbol") {
		t.Fatalf("got %v", err)
	}
}

func TestReservedReceiverVariable(t *testing.T) {
	plan, err := PlanRaw(&cmodel.Header{}, Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = plan.RenderWrappers(Outputs{}, nil, Wrappers{CAPIImportPath: "example.org/capi", Receivers: []WrapperReceiver{{GoType: "DB", Var: "capi"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "reserved receiver variable") {
		t.Fatalf("got %v", err)
	}
}

func TestEnumValidation(t *testing.T) {
	for _, tc := range []struct {
		name, decl, constant, want string
		index                      int
		params                     map[int]classify.ParamClaim
	}{
		{"overflow", "int op", "2147483648", "invalid or duplicate enum constant", 0, nil},
		{"consumed length", "const void *buf, int len", "1", "enum parameter 1 is unused", 1, map[int]classify.ParamClaim{0: {Kind: classify.BytesIn, Length: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, pc := safetyConfig()
			pc.DefineNamePattern = `FOO_\w+`
			h := cparse.Parse([]byte("#define FOO_OK 0\n#define FOO_VERB "+tc.constant+"\nFOO_API int foo_test("+tc.decl+");"), pc)
			spec := classify.Spec{Annotations: map[string]classify.Annotation{"foo_test": {Return: classify.RC, Params: tc.params, Enum: map[int][]string{tc.index: {"FOO_VERB"}}}}}
			if err := spec.Validate(h.Functions); err != nil {
				t.Fatal(err)
			}
			bindings, err := classify.Classify(h.Functions, nil, spec)
			if err != nil {
				t.Fatal(err)
			}
			_, err = GenerateWrappers(t.TempDir(), h.Header, cfg, bindings, Wrappers{PackageName: "foo", CAPIImportPath: "example.org/raw", FuncsPath: "foo.go", SuccessCode: "FOO_OK"}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

package classify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
)

var fooConfig = cparse.Config{
	APIMacro:            "FOO_API",
	Markers:             map[string]string{"FOO_OLD": "deprecated"},
	FunctionNamePattern: `foo_\w+`,
}

const fooHeader = `
typedef struct foo foo;
typedef struct foo_item foo_item;
typedef long long foo_int64;
typedef void (*foo_dtor)(void*);
typedef const char *foo_path;
FOO_API int foo_open(const char *path, foo **out);
FOO_API int foo_close(foo*);
FOO_API int foo_count(foo*);
FOO_API int foo_item_new(foo*, int kind, foo_item **item);
FOO_API int foo_item_set_blob(foo_item*, int col, const void *data, int n, void(*)(void*));
FOO_API int foo_item_set_raw(foo_item*, const void *data, foo_int64 n, foo_dtor);
FOO_API int foo_item_read(foo_item*, void *buf, int n);
FOO_API int foo_status(foo*, int op, int *cur, foo_int64 *hi);
FOO_API int foo_exec(foo*, const char *sql, char **errmsg);
FOO_API int foo_busy_handler(foo*, int(*)(void*,int), void*);
FOO_API const char *foo_errmsg(foo*);
FOO_API char *foo_expanded(foo*);
FOO_API char *foo_temp(foo*);
FOO_API foo *foo_item_owner(foo_item*);
FOO_API void foo_free(void*);
FOO_API int foo_item_peek(foo_item*, const void *raw);
FOO_API FOO_OLD int foo_legacy(foo*);
FOO_API int foo_printf(foo*, const char*, ...);
FOO_API int foo_conflict(foo*);
FOO_API int foo_written(foo*);
FOO_API double foo_ratio(foo*);
FOO_API void foo_free_list(char **result);
FOO_API foo_path foo_path_of(foo*);
FOO_API foo_path foo_path_raw(foo*);
FOO_API int foo_item_step(foo_item*, int n);
FOO_API int foo_item_rows(foo_item*);
`

func fooSpec() Spec {
	return Spec{
		Handles: []Handle{
			{CType: "foo", GoType: "DB", StripPrefixes: []string{"foo_"}},
			{CType: "foo_item", GoType: "Item", StripPrefixes: []string{"foo_item_", "foo_"}},
		},
		IntReturns: []IntReturnRule{
			{"foo_count", Value},
			{"foo_busy_handler", RC},
			{"foo_close", RC},
			{"foo_conflict", RC},
			{"foo_exec", RC},
			{"foo_item_new", RC},
			{"foo_item_peek", RC},
			{"foo_item_read", RC},
			{"foo_item_rows", RC},
			{"foo_item_set_blob", RC},
			{"foo_item_set_raw", RC},
			{"foo_item_step", RC},
			{"foo_legacy", RC},
			{"foo_open", RC},
			{"foo_printf", RC},
			{"foo_status", RC},
			{"foo_written", RC},
		},
		Annotations: map[string]Annotation{
			"foo_open":          {Params: map[int]ParamClaim{0: {Kind: StrIn}, 1: {Kind: OutHandle}}},
			"foo_item_new":      {Params: map[int]ParamClaim{2: {Kind: OutHandle}}},
			"foo_item_set_blob": {Params: map[int]ParamClaim{2: {Kind: BytesIn, Length: 3, Transient: true}}},
			"foo_item_set_raw":  {Params: map[int]ParamClaim{1: {Kind: BytesIn, Length: 2, Transient: true}}},
			"foo_item_read":     {Params: map[int]ParamClaim{1: {Kind: BytesOut, Length: 2}}},
			"foo_status":        {Params: map[int]ParamClaim{2: {Kind: OutScalar}, 3: {Kind: OutScalar}}},
			"foo_exec":          {Params: map[int]ParamClaim{1: {Kind: StrIn}, 2: {Kind: ErrmsgOut}}},
			"foo_errmsg":        {OwnedReturn: Borrowed},
			"foo_expanded":      {OwnedReturn: Free},
			"foo_written":       {HandWritten: true},
			"foo_path_of":       {OwnedReturn: Borrowed},
			"foo_item_step":     {DoneCodes: []string{"FOO_DONE"}},
		},
		Skips:         []SkipRule{{Deprecated: true, Reason: "deprecated"}},
		Initialisms:   map[string]bool{"SQL": true},
		StripPrefixes: []string{"foo_"},
	}
}

func classifyFoo(t *testing.T, spec Spec) map[string]Binding {
	t.Helper()
	h := cparse.Parse([]byte(fooHeader), fooConfig)
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(h.Functions); err != nil {
		t.Fatal(err)
	}
	bindings, err := Classify(h.Functions, defs, spec)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]Binding, len(bindings))
	for _, b := range bindings {
		out[b.Func.CName] = b
	}
	return out
}

func kinds(ms []Marshal) string {
	parts := make([]string, len(ms))
	for i, m := range ms {
		parts[i] = m.Kind.String()
	}
	return strings.Join(parts, ",")
}

func TestClassify(t *testing.T) {
	bindings := classifyFoo(t, fooSpec())
	for _, tc := range []struct {
		name, status, reason, symbol, params, results string
	}{
		{"foo_open", "safe", "", "Open", "strIn,outHandle", "outHandle,resultCode"},
		{"foo_close", "safe", "", "DB.Close", "receiver", "resultCode"},
		{"foo_count", "safe", "", "DB.Count", "receiver", "scalar"},
		{"foo_item_new", "safe", "", "DB.ItemNew", "receiver,scalar,outHandle", "outHandle,resultCode"},
		{"foo_item_set_blob", "safe", "", "Item.SetBlob", "receiver,scalar,bytesIn", "resultCode"},
		{"foo_item_set_raw", "safe", "", "Item.SetRaw", "receiver,bytesIn", "resultCode"},
		{"foo_item_read", "safe", "", "Item.Read", "receiver,bytesOut", "resultCode"},
		{"foo_status", "safe", "", "DB.Status", "receiver,scalar,outScalar,outScalar", "outScalar,outScalar,resultCode"},
		{"foo_exec", "safe", "", "DB.Exec", "receiver,strIn,errmsgOut", "errmsgOut,resultCode"},
		{"foo_busy_handler", "raw", "callback", "", "", ""},
		{"foo_errmsg", "safe", "", "DB.Errmsg", "receiver", "borrowedStrRet"},
		{"foo_expanded", "safe", "", "DB.Expanded", "receiver", "ownedStrRet"},
		{"foo_temp", "raw", "unclaimed-return:char*", "", "", ""},
		{"foo_item_owner", "raw", "unclaimed-return:foo*", "", "", ""},
		{"foo_free", "raw", "unclaimed-param:0:void*", "", "", ""},
		{"foo_item_peek", "raw", "unclaimed-param:1:const void*", "", "", ""},
		{"foo_legacy", "skipped", "deprecated", "", "", ""},
		{"foo_printf", "raw", "variadic", "", "", ""},
		{"foo_written", "skipped", "hand-written", "", "", ""},
		{"foo_ratio", "safe", "", "DB.Ratio", "receiver", "scalar"},
		{"foo_free_list", "raw", "unclaimed-param:0:char**", "", "", ""},
		{"foo_path_of", "safe", "", "DB.PathOf", "receiver", "borrowedStrRet"},
		{"foo_path_raw", "raw", "unclaimed-return:foo_path", "", "", ""},
		{"foo_item_step", "safe", "", "Item.Step", "receiver,scalar", "resultCode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, ok := bindings[tc.name]
			if !ok {
				t.Fatal("not classified")
			}
			got := []string{b.Status.String(), b.Reason, b.Symbol(), kinds(b.Params), kinds(b.Results)}
			if b.Status != Safe {
				got[2] = ""
			}
			want := []string{tc.status, tc.reason, tc.symbol, tc.params, tc.results}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}

	blob := bindings["foo_item_set_blob"].Params[2]
	if blob.Len != 3 || blob.Dtor != 4 {
		t.Errorf("set_blob bytesIn: %+v", blob)
	}
	if raw := bindings["foo_item_set_raw"].Params[1]; raw.Len != 2 || raw.Dtor != 3 {
		t.Errorf("set_raw bytesIn: %+v", raw)
	}
	if out := bindings["foo_open"].Params[1]; out.Handle == nil || out.Handle.GoType != "DB" {
		t.Errorf("open constructor handle: %+v", out)
	}
	if got := bindings["foo_item_step"].DoneCodes; len(got) != 1 || got[0] != "FOO_DONE" {
		t.Errorf("item step done codes: %v", got)
	}
	if b := bindings["foo_item_read"]; b.Receiver.GoType != "Item" {
		t.Errorf("item receiver: %+v", b)
	}
}

func TestClassifyUnmatchedIntReturn(t *testing.T) {
	spec := fooSpec()
	spec.IntReturns = []IntReturnRule{{"foo_count", Value}}
	delete(spec.Annotations, "foo_item_step")
	b := classifyFoo(t, spec)["foo_close"]
	if b.Status != Raw || b.Reason != "ambiguous-int-return" {
		t.Fatalf("got %v %q", b.Status, b.Reason)
	}
}

func TestClassifyNullable(t *testing.T) {
	spec := fooSpec()
	ann := spec.Annotations["foo_open"]
	ann.Nullable = []int{0}
	spec.Annotations["foo_open"] = ann
	if got := classifyFoo(t, spec)["foo_open"].Params[0].Kind; got != StrInNullable {
		t.Fatalf("got %v", got)
	}
}

func TestClassifyCollisions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("db.go", "package foo\ntype DB struct{}\nfunc (db *DB) Conflict() error { return nil }\nfunc (db *DB) Written() {}\n")
	write("wrap_gen.go", "package foo\nfunc (db *DB) Count() int { return 0 }\n")
	write("db_test.go", "package foo\nfunc (db *DB) Close() {}\n")

	spec := fooSpec()
	spec.TargetDir = dir
	h := cparse.Parse([]byte(fooHeader), fooConfig)
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Classify(h.Functions, defs, spec); err == nil || !strings.Contains(err.Error(), "foo_conflict: DB.Conflict collides") {
		t.Fatalf("got %v, want collision error", err)
	}

	for _, ann := range []Annotation{{Rename: "ConflictRaw"}, {Skip: true, Reason: "manual"}, {HandWritten: true}} {
		spec.Annotations["foo_conflict"] = ann
		bindings, err := Classify(h.Functions, defs, spec)
		if err != nil {
			t.Fatalf("%+v: %v", ann, err)
		}
		for _, b := range bindings {
			if b.Func.CName == "foo_conflict" && ann.HandWritten && (b.Status != Skipped || b.Reason != "hand-written") {
				t.Fatalf("hand-written: %+v", b)
			}
		}
	}
}

func TestClassifyDuplicateSymbol(t *testing.T) {
	spec := fooSpec()
	spec.Annotations["foo_conflict"] = Annotation{Rename: "Close"}
	h := cparse.Parse([]byte(fooHeader), fooConfig)
	defs, _ := cmodel.SelectTypedefs(h.Typedefs, nil)
	if _, err := Classify(h.Functions, defs, spec); err == nil || !strings.Contains(err.Error(), "both map to DB.Close") {
		t.Fatalf("got %v", err)
	}
}

func TestReport(t *testing.T) {
	bindings := []Binding{
		{Func: cmodel.Function{CName: "foo_b"}, Status: Raw, Reason: "ambiguous-int-return"},
		{Func: cmodel.Function{CName: "foo_a"}, Status: Safe, Receiver: &Handle{GoType: "DB"}, GoName: "A"},
		{Func: cmodel.Function{CName: "foo_c"}, Status: Skipped, Reason: "hand-written"},
	}
	bindings = append(bindings, Binding{Func: cmodel.Function{CName: "foo_d"}, Status: Safe, GoName: "D"})
	want := "# safe=2 raw=1 skipped=1 unsupported=0 total=4 wrapped=1\n" +
		"c_name\tstatus\tgo_symbol\twrapper\treason\n" +
		"foo_a\tsafe\tDB.A\tyes\t\n" +
		"foo_b\traw\t\t\tambiguous-int-return\n" +
		"foo_c\tskipped\t\t\thand-written\n" +
		"foo_d\tsafe\tD\tno\tpending-marshal:strIn\n"
	if got := Report(bindings, map[string]string{"foo_d": "pending-marshal:strIn"}); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	for reason, want := range map[string]bool{"ambiguous-ownership": true, "unclaimed-param:1:void*": true, "callback": false, "utf16": false} {
		if Unclassified(reason) != want {
			t.Errorf("Unclassified(%q) != %t", reason, want)
		}
	}
}

func TestPointerClaimsFailClosed(t *testing.T) {
	spec := fooSpec()
	for _, name := range []string{"foo_open", "foo_item_set_blob", "foo_status", "foo_exec", "foo_errmsg"} {
		delete(spec.Annotations, name)
	}
	bindings := classifyFoo(t, spec)
	for _, name := range []string{"foo_open", "foo_item_set_blob", "foo_status", "foo_exec", "foo_errmsg"} {
		if b := bindings[name]; b.Status != Raw || !strings.HasPrefix(b.Reason, "unclaimed-") {
			t.Errorf("%s: got %s (%s)", name, b.Status, b.Reason)
		}
	}
	h := cparse.Parse([]byte(fooHeader), fooConfig)
	defs, err := cmodel.SelectTypedefs(h.Typedefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec.Annotations["foo_status"] = Annotation{Params: map[int]ParamClaim{1: {Kind: OutScalar}}}
	if _, err := Classify(h.Functions, defs, spec); err == nil || !strings.Contains(err.Error(), "foo_status: incompatible outScalar claim") {
		t.Fatalf("expected incompatible claim error, got %v", err)
	}
}

func TestDoneCodesRequireRC(t *testing.T) {
	h := cparse.Parse([]byte(fooHeader), fooConfig)
	for _, kind := range []IntReturnKind{Value, Bool} {
		spec := fooSpec()
		spec.Annotations["foo_item_rows"] = Annotation{Return: kind, DoneCodes: []string{"FOO_DONE"}}
		if _, err := Classify(h.Functions[len(h.Functions)-1:], nil, spec); err == nil || !strings.Contains(err.Error(), "done codes require a result-code return") {
			t.Fatalf("got %v", err)
		}
	}
}

package emit

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func TestLowerDefines(t *testing.T) {
	values := []string{"1", "(BASE | (2 << 3))", "(~BASE)", `"https://host/~"`, "1.5", "extern", "", "BUILD", "2", "call(1)", "(1/0)"}
	names := []string{"BASE", "MASK", "NOT", "URL", "FLOAT", "EXT", "EMPTY", "ALIAS", "BUILD", "CALL", "BAD"}
	var input []cmodel.Define
	for i, name := range names {
		input = append(input, cmodel.Define{CName: name, Value: values[i]})
	}
	var logs []string
	got := lowerDefines(input, cmodel.DefineConfig{SkipDefines: []string{"BUILD"}}, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	want := append([]cmodel.Define(nil), input[:5]...)
	want[2].Value = "(^BASE)"
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("constants: %+v, want %+v", got, want)
	}
	if len(logs) != 6 || !strings.Contains(logs[2], "references non-emitted name BUILD") || !strings.Contains(logs[3], "excluded by spec") {
		t.Fatalf("skip diagnostics: %v", logs)
	}
}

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

func TestCConstantOperatorsAndSuffixes(t *testing.T) {
	input := []cmodel.Define{
		{CName: "HEX", Value: "0xFEULL"}, {CName: "DEC", Value: "42Lu"}, {CName: "MASK", Value: "(15 & 7)"},
		{CName: "DIV", Value: "1/2"}, {CName: "MOD", Value: "5%2"}, {CName: "XOR", Value: "1^2"},
	}
	logs := 0
	got := lowerDefines(input, cmodel.DefineConfig{}, func(string, ...any) { logs++ })
	want := append([]cmodel.Define(nil), input[:3]...)
	want[0].Value = "0xFE"
	want[1].Value = "42"
	if !reflect.DeepEqual(got, want) || logs != 3 {
		t.Fatalf("got %+v with %d skips, want %+v", got, logs, want)
	}
}

func TestRejectTextualExpansionOfBareMacro(t *testing.T) {
	var logs []string
	got := lowerDefines([]cmodel.Define{{CName: "A", Value: "1+2"}, {CName: "B", Value: "A*3"}, {CName: "C", Value: "(1+2)"}, {CName: "D", Value: "C*3"}}, cmodel.DefineConfig{}, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	want := []cmodel.Define{{CName: "A", Value: "1+2"}, {CName: "C", Value: "(1+2)"}, {CName: "D", Value: "C*3"}}
	if !reflect.DeepEqual(got, want) || len(logs) != 1 || !strings.Contains(logs[0], "skipping define B: references unparenthesized expression macro A") {
		t.Fatalf("got %+v; skips: %v", got, logs)
	}
}

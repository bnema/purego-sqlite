// Command sqlitegen generates Go bindings for sqlite3.h using purego.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"bnema.dev/purego-sqlite/internal/bindgen/classify"
	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/cparse"
	"bnema.dev/purego-sqlite/internal/bindgen/emit"
)

func main() {
	header := flag.String("header", os.Getenv(headerEnv), headerHelp)
	outputDir := flag.String("output-dir", ".", "output root directory")
	srcRoot := flag.String("source-root", ".", "project root containing hand-written code")
	flag.Parse()

	log.SetFlags(0)
	log.SetPrefix(emitConfig.GeneratorName + ": ")

	if err := run(*header, *srcRoot, *outputDir); err != nil {
		log.Fatal(err)
	}
}

// run generates bindings into outDir. srcRoot is the project root scanned for
// hand-written methods that generated wrappers must not shadow.
func run(header, srcRoot, outDir string) error {
	data := defaultHeader
	if header != "" {
		var err error
		data, err = os.ReadFile(header)
		if err != nil {
			return fmt.Errorf("read header %s: %w", header, err)
		}
	}
	hdr := cparse.Parse(data, parseConfig)
	log.Printf("parsed %d functions, %d defines", len(hdr.Functions), len(hdr.Defines))
	for _, d := range hdr.Unsupported {
		log.Printf("header:%d: %s: %s", d.Line, d.Reason, d.Text)
	}

	cfg := emitConfig
	cfg.AllowMissingOverrides = !bytes.Equal(data, defaultHeader)
	bindings, err := classifyHeader(hdr.Header, srcRoot, cfg.AllowMissingOverrides)
	if err != nil {
		return err
	}
	if cfg.ParamOverrides, err = nullableOverrides(cfg.ParamOverrides, classifySpec); err != nil {
		return err
	}
	plan, err := emit.PlanRaw(hdr.Header, cfg, log.Printf)
	if err != nil {
		return err
	}
	outputs := emit.Outputs{}
	pending, err := plan.RenderWrappers(outputs, bindings, wrappers, log.Printf)
	if err != nil {
		return err
	}
	rx := reexport
	declared, err := classify.HandWrittenMethods(filepath.Join(srcRoot, targetDir))
	if err != nil {
		return err
	}
	rx.Reserved = declared[""]
	for _, b := range bindings {
		if b.Status == classify.Safe && b.Receiver == nil && pending[b.Func.CName] == "" {
			rx.Reserved[b.GoName] = true
		}
	}
	if err := plan.RenderReexports(outputs, rx, log.Printf); err != nil {
		return err
	}
	if err := plan.Render(outputs); err != nil {
		return err
	}
	for _, d := range hdr.Unsupported {
		name := fmt.Sprintf("<header:%d>", d.Line)
		if found := declarationName.FindString(d.Text); found != "" {
			name = found
		}
		bindings = append(bindings, classify.Binding{Func: cmodel.Function{CName: name}, Status: classify.Unsupported, Reason: fmt.Sprintf("header:%d: %s: %s", d.Line, d.Reason, d.Text)})
	}
	if err := outputs.Add(wrappedSymbols, classify.WrappedSymbols(bindings, pending)); err != nil {
		return err
	}
	if err := outputs.Add(coverageReport, classify.Report(bindings, pending)); err != nil {
		return err
	}
	if err := outputs.Write(outDir, log.Printf); err != nil {
		return err
	}
	log.Println("done")
	return nil
}

// classifyHeader classifies every parsed function. Stale spec selectors are
// errors for the vendored header and warnings for partial headers.
func classifyHeader(hdr *cmodel.Header, srcRoot string, partial bool) ([]classify.Binding, error) {
	spec := classifySpec
	if err := spec.ValidatePartial(hdr.Functions, partial); err != nil {
		return nil, fmt.Errorf("classification spec: %w", err)
	}
	spec.TargetDir = filepath.Join(srcRoot, spec.TargetDir)
	defs, err := cmodel.SelectTypedefs(hdr.Typedefs, emitConfig.TypedefChoice)
	if err != nil {
		return nil, err
	}
	bindings, err := classify.Classify(hdr.Functions, defs, spec)
	if err != nil {
		return nil, err
	}
	counts := make(map[classify.Status]int)
	for _, b := range bindings {
		counts[b.Status]++
	}
	log.Printf("classified: safe %d, raw %d, skipped %d", counts[classify.Safe], counts[classify.Raw], counts[classify.Skipped])
	return bindings, nil
}

// nullableOverrides lowers every Nullable string parameter of the
// classification spec to *byte in the raw bindings, so the spec remains the
// single source of truth for NULL-able parameters.
func nullableOverrides(base map[string]map[int]string, spec classify.Spec) (map[string]map[int]string, error) {
	out := make(map[string]map[int]string, len(base))
	for name, params := range base {
		out[name] = maps.Clone(params)
	}
	nullable := spec.NullableParams()
	for _, name := range slices.Sorted(maps.Keys(nullable)) {
		indices := nullable[name]
		for _, i := range indices {
			if prev, ok := out[name][i]; ok {
				return nil, fmt.Errorf("%s parameter %d: nullable annotation conflicts with parameter override %q", name, i, prev)
			}
			if out[name] == nil {
				out[name] = make(map[int]string)
			}
			out[name][i] = "*byte"
		}
	}
	return out, nil
}

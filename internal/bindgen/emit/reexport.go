package emit

import (
	"fmt"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
	"bnema.dev/purego-sqlite/internal/bindgen/naming"
)

// Reexport configures constants and error sentinels generated into a
// hand-written public package. Constants are grouped by Config.DefineCategory
// and filtered by Config.Defines and the public category allowlist.
type Reexport struct {
	PackageName      string
	SourceImportPath string   // package declaring the raw constants
	ConstsPath       string   // output path relative to the output root
	ErrorsPath       string   // output path relative to the output root
	ConstCategories  []string // nil re-exports all categories
	Reserved         map[string]bool
	Errors           ErrorSentinels
}

// ErrorSentinels derives one sentinel per primary result code and per
// extended code written as (PRIMARY | (n<<8)).
type ErrorSentinels struct {
	Category   string            // define category holding primary result codes
	TrimPrefix string            // C prefix removed before naming
	NamePrefix string            // Go sentinel prefix, e.g. "Err"; the rest is the lower-cased C name in PascalCase
	TypeName   string            // error struct with Code, ExtendedCode and Msg fields
	Exclude    []string          // primary codes that are not errors; their extended codes are dropped too
	Messages   map[string]string // primary C name to message, required for every sentinel
	Renames    map[string]string // C name to Go sentinel name
}

type reexportGroup struct {
	Name  string
	Names []string
}

type sentinel struct {
	GoName, CName, Primary, Msg string
	Extended                    bool
}

type reexportData struct {
	GeneratorName, PackageName, SourceImportPath, SourcePackage, TypeName string
	Groups                                                                []reexportGroup
	Sentinels                                                             []sentinel
}

var extendedCode = regexp.MustCompile(`^\(\s*([A-Za-z_]\w*)\s*\|\s*\(\s*([0-9]+)\s*<<\s*8\s*\)\s*\)$`)

// GenerateReexports renders the constant and error files of a Reexport.
// Names that collide with Reserved identifiers are errors.
func GenerateReexports(root string, hdr *cmodel.Header, cfg Config, rx Reexport, logf func(string, ...any)) error {
	outputs := Outputs{}
	if err := renderReexports(outputs, groupDefines(hdr.Defines, cfg, func(string, ...any) {}), cfg, rx, logf); err != nil {
		return err
	}
	return outputs.Write(root, logf)
}

func (p *RawPlan) RenderReexports(outputs Outputs, rx Reexport, logf func(string, ...any)) error {
	return renderReexports(outputs, p.data.Groups, p.data.Config, rx, logf)
}

func renderReexports(outputs Outputs, groups []enumGroup, cfg Config, rx Reexport, logf func(string, ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	for _, p := range []string{rx.ConstsPath, rx.ErrorsPath} {
		if !filepath.IsLocal(p) {
			return fmt.Errorf("non-local output path %q", p)
		}
	}
	source := rx.SourceImportPath[strings.LastIndex(rx.SourceImportPath, "/")+1:]
	if !token.IsIdentifier(source) {
		return fmt.Errorf("source import path %q does not end in an identifier", rx.SourceImportPath)
	}
	data := reexportData{
		GeneratorName: cfg.GeneratorName, PackageName: rx.PackageName,
		SourceImportPath: rx.SourceImportPath, SourcePackage: source, TypeName: rx.Errors.TypeName,
	}
	var defines []cmodel.Define
	exported := make(map[string]bool)
	for _, g := range groups {
		defines = append(defines, g.Defines...)
		if rx.ConstCategories != nil && !slices.Contains(rx.ConstCategories, g.Name) {
			continue
		}
		group := reexportGroup{Name: g.Name}
		for _, d := range g.Defines {
			if rx.Reserved[d.CName] {
				return fmt.Errorf("constant %s collides with hand-written code in package %s", d.CName, rx.PackageName)
			}
			group.Names = append(group.Names, d.CName)
			exported[d.CName] = true
		}
		data.Groups = append(data.Groups, group)
	}
	sentinels, err := errorSentinels(defines, cfg, rx, logf)
	if err != nil {
		return err
	}
	for _, s := range sentinels {
		if exported[s.GoName] {
			return fmt.Errorf("sentinel %s collides with a public constant", s.GoName)
		}
		if !exported[s.Primary] || !exported[s.CName] {
			return fmt.Errorf("constant categories must include result code %s used by %s", s.CName, s.GoName)
		}
	}
	data.Sentinels = sentinels
	logf("reexported constants: %d, error sentinels: %d", len(exported), len(sentinels))

	for _, file := range []File{{"consts.tmpl", rx.ConstsPath}, {"errors.tmpl", rx.ErrorsPath}} {
		out, err := emitTemplate(file.Template, data)
		if err != nil {
			return fmt.Errorf("emit %s: %w", file.Path, err)
		}
		if err := outputs.Add(file.Path, out); err != nil {
			return err
		}
	}
	return nil
}

func errorSentinels(defines []cmodel.Define, cfg Config, rx Reexport, logf func(string, ...any)) ([]sentinel, error) {
	es := rx.Errors
	// Policy for codes absent from a partial header is a warning, like overrides.
	stale := func(err error) error {
		if !cfg.AllowMissingOverrides {
			return err
		}
		logf("warning: %v", err)
		return nil
	}
	category := func(name string) string {
		if cfg.DefineCategory == nil {
			return "Other"
		}
		return cfg.DefineCategory(name)
	}
	primary := make(map[string]bool)
	for _, d := range defines {
		if category(d.CName) == es.Category {
			primary[d.CName] = true
		}
	}
	for _, name := range es.Exclude {
		if !primary[name] {
			if err := stale(fmt.Errorf("error sentinel exclusion %s is not a primary result code", name)); err != nil {
				return nil, err
			}
		}
	}
	used := make(map[string]bool)
	var out []sentinel
	for _, d := range defines {
		s := sentinel{CName: d.CName, Primary: d.CName}
		if m := extendedCode.FindStringSubmatch(d.Value); m != nil && primary[m[1]] {
			s.Primary, s.Extended = m[1], true
		} else if !primary[d.CName] {
			continue
		}
		if slices.Contains(es.Exclude, s.Primary) {
			continue
		}
		msg, ok := es.Messages[s.Primary]
		if !ok {
			return nil, fmt.Errorf("error sentinel %s has no message for %s", d.CName, s.Primary)
		}
		s.Msg = strconv.Quote(msg)
		s.GoName = es.Renames[d.CName]
		if s.GoName == "" {
			s.GoName = es.NamePrefix + naming.Pascal(strings.ToLower(strings.TrimPrefix(d.CName, es.TrimPrefix)), cfg.Initialisms)
		}
		if !token.IsIdentifier(s.GoName) || !token.IsExported(s.GoName) {
			return nil, fmt.Errorf("error sentinel %s: invalid Go name %q", d.CName, s.GoName)
		}
		if rx.Reserved[s.GoName] {
			return nil, fmt.Errorf("error sentinel %s collides with hand-written code in package %s", s.GoName, rx.PackageName)
		}
		if used[s.GoName] {
			return nil, fmt.Errorf("duplicate error sentinel %s", s.GoName)
		}
		used[s.GoName] = true
		out = append(out, s)
	}
	known := make(map[string]bool, len(out))
	for _, s := range out {
		known[s.CName] = true
	}
	for _, m := range []map[string]string{es.Messages, es.Renames} {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !known[k] {
				if err := stale(fmt.Errorf("error sentinel policy refers to unknown result code %s", k)); err != nil {
					return nil, err
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].GoName < out[j].GoName })
	return out, nil
}

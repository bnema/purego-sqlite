package classify

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// HandWrittenMethods parses the non-generated, non-test Go files in dir and
// returns declared names by receiver type. Package-level functions, types,
// variables and constants are listed under the empty receiver.
func HandWrittenMethods(dir string) (map[string]map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("scan hand-written code: %w", err)
	}
	names := make(map[string]map[string]bool)
	add := func(recv, name string) {
		if names[recv] == nil {
			names[recv] = make(map[string]bool)
		}
		names[recv][name] = true
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_gen.go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("scan hand-written code: %w", err)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				add(receiverName(d.Recv), d.Name.Name)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						add("", s.Name.Name)
						if st, ok := s.Type.(*ast.StructType); ok {
							for _, field := range st.Fields.List {
								for _, id := range field.Names {
									add(s.Name.Name, id.Name)
								}
								if len(field.Names) == 0 {
									add(s.Name.Name, embeddedName(field.Type))
								}
							}
						}
					case *ast.ValueSpec:
						for _, id := range s.Names {
							add("", id.Name)
						}
					}
				}
			}
		}
	}
	return names, nil
}

func receiverName(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	return embeddedName(recv.List[0].Type)
}

func embeddedName(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		case *ast.SelectorExpr:
			return e.Sel.Name
		default:
			return ""
		}
	}
}

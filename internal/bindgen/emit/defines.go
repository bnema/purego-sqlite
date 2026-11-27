package emit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"bnema.dev/purego-sqlite/internal/bindgen/cmodel"
)

func lowerDefines(defines []cmodel.Define, cfg cmodel.DefineConfig, logf func(string, ...any)) []cmodel.Define {
	pkg := types.NewPackage("bindings", "bindings")
	var out []cmodel.Define
	for _, d := range defines {
		var reason error
		switch {
		case slices.Contains(cfg.SkipDefines, d.CName), cfg.SkipValue != nil && cfg.SkipValue(d.Value):
			reason = fmt.Errorf("excluded by spec")
		case pkg.Scope().Lookup(d.CName) != nil:
			reason = fmt.Errorf("already emitted")
		default:
			d.Value = lowerComplement(d.Value)
			reason = checkConstant(pkg, d)
		}
		if reason != nil {
			logf("skipping define %s: %v", d.CName, reason)
			continue
		}
		out = append(out, d)
	}
	return out
}

func checkConstant(pkg *types.Package, d cmodel.Define) error {
	fset := token.NewFileSet()
	expr, err := parser.ParseExprFrom(fset, "", d.Value, 0)
	if err != nil {
		return fmt.Errorf("not a constant expression")
	}
	var invalid ast.Node
	ast.Inspect(expr, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil, *ast.ParenExpr, *ast.UnaryExpr, *ast.BinaryExpr:
		case *ast.BasicLit:
			switch n.Kind {
			case token.INT, token.FLOAT, token.STRING, token.CHAR:
			default:
				invalid = n
			}
		case *ast.Ident:
			if pkg.Scope().Lookup(n.Name) == nil {
				invalid = n
			}
		default:
			invalid = n
		}
		return invalid == nil
	})
	if id, ok := invalid.(*ast.Ident); ok {
		return fmt.Errorf("references non-emitted name %s", id.Name)
	}
	if invalid != nil {
		return fmt.Errorf("unsupported constant expression")
	}
	var info types.Info
	info.Types = make(map[ast.Expr]types.TypeAndValue)
	if err := types.CheckExpr(fset, pkg, token.NoPos, expr, &info); err != nil {
		return err
	}
	tv := info.Types[expr]
	if tv.Value == nil {
		return fmt.Errorf("not a constant expression")
	}
	switch tv.Value.Kind() {
	case constant.Int, constant.Float, constant.String, constant.Bool:
	default:
		return fmt.Errorf("unsupported constant value")
	}
	pkg.Scope().Insert(types.NewConst(token.NoPos, pkg, d.CName, tv.Type, tv.Value))
	return nil
}

// Go spells the C bitwise complement operator ^. Leave quoted text alone.
func lowerComplement(value string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case quote != 0:
			if c == '\\' && i+1 < len(value) {
				b.WriteByte(c)
				i++
				c = value[i]
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '~':
			c = '^'
		}
		b.WriteByte(c)
	}
	return b.String()
}

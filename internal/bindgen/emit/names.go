package emit

import "bnema.dev/purego-sqlite/internal/bindgen/naming"

// goName converts a C identifier using the configured transform or PascalCase.
func (p Config) goName(name string) string {
	if p.NameTransform != nil {
		return p.NameTransform(name)
	}
	return naming.Pascal(name, p.Initialisms)
}

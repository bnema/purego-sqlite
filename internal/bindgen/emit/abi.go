package emit

import "bnema.dev/purego-sqlite/internal/bindgen/cmodel"

// callbackTypes finds function-pointer typedefs and aliases of those typedefs.
func callbackTypes(typedefs []cmodel.Typedef) map[string]bool {
	callbacks := make(map[string]bool)
	for _, td := range typedefs {
		if td.Kind == cmodel.TypedefFuncPtr {
			callbacks[td.Name] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, td := range typedefs {
			if td.Kind == cmodel.TypedefAlias && td.Type.Kind == cmodel.TypeNamed && callbacks[td.Type.Name] && !callbacks[td.Name] {
				callbacks[td.Name] = true
				changed = true
			}
		}
	}
	return callbacks
}

func lowerABI(fn *cmodel.Function, callbacks map[string]bool) {
	for i := range fn.Params {
		p := &fn.Params[i]
		if p.Type.Kind == cmodel.TypeFuncPtr || (p.Type.Kind == cmodel.TypeNamed && callbacks[p.Type.Name]) {
			p.GoType = "uintptr"
		}
	}
	// Preserve the address of mutable C strings; ownership is API-specific.
	t := fn.ReturnType
	if t.Kind == cmodel.TypePointer && t.Elem != nil && t.Elem.Kind == cmodel.TypeScalar && t.Elem.Name == "char" && !t.Elem.Const {
		fn.ReturnGoType = "*byte"
	}
}

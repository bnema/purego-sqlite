package classify

import (
	"fmt"
	"sort"
	"strings"
)

// Report renders a tab-separated coverage report sorted by C name. The first
// line summarizes status counts; the second is the column header. pending maps
// safe bindings that have no generated wrapper to the reason, which is shown
// in the reason column with wrapper=no.
func Report(bindings []Binding, pending map[string]string) string {
	sorted := append([]Binding(nil), bindings...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Func.CName < sorted[j].Func.CName })
	counts := make(map[Status]int)
	wrapped := 0
	for _, b := range sorted {
		counts[b.Status]++
		if _, ok := pending[b.Func.CName]; b.Status == Safe && !ok {
			wrapped++
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# safe=%d raw=%d skipped=%d unsupported=%d total=%d wrapped=%d\n", counts[Safe], counts[Raw], counts[Skipped], counts[Unsupported], len(sorted), wrapped)
	sb.WriteString("c_name\tstatus\tgo_symbol\twrapper\treason\n")
	for _, b := range sorted {
		symbol, wrapper, reason := "", "", b.Reason
		if b.Status == Safe {
			symbol, wrapper = b.Symbol(), "yes"
			if why, ok := pending[b.Func.CName]; ok {
				wrapper, reason = "no", why
			}
		}
		fmt.Fprintf(&sb, "%s\t%s\t%s\t%s\t%s\n", b.Func.CName, b.Status, symbol, wrapper, tsvField(reason))
	}
	return sb.String()
}

func tsvField(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ").Replace(s)
}

// Unclassified reports whether a reason means the rules could not decide,
// rather than a deliberate policy such as a skip or a callback.
func Unclassified(reason string) bool {
	return strings.HasPrefix(reason, "ambiguous-") || strings.HasPrefix(reason, "unclaimed")
}

// WrappedSymbols lists C names actually emitted as public wrappers.
func WrappedSymbols(bindings []Binding, pending map[string]string) string {
	var names []string
	for _, b := range bindings {
		if _, pending := pending[b.Func.CName]; b.Status == Safe && !pending {
			names = append(names, b.Func.CName)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, "\n") + "\n"
}

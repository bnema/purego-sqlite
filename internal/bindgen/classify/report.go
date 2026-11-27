package classify

import (
	"fmt"
	"sort"
	"strings"
)

// Report renders a tab-separated coverage report sorted by C name. The first
// line summarizes status counts; the second is the column header.
func Report(bindings []Binding) string {
	sorted := append([]Binding(nil), bindings...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Func.CName < sorted[j].Func.CName })
	counts := make(map[Status]int)
	for _, b := range sorted {
		counts[b.Status]++
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# safe=%d raw=%d skipped=%d total=%d\n", counts[Safe], counts[Raw], counts[Skipped], len(sorted))
	sb.WriteString("c_name\tstatus\tgo_symbol\treason\n")
	for _, b := range sorted {
		symbol := ""
		if b.Status == Safe {
			symbol = b.Symbol()
		}
		fmt.Fprintf(&sb, "%s\t%s\t%s\t%s\n", b.Func.CName, b.Status, symbol, tsvField(b.Reason))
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

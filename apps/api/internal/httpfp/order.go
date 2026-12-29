// Package httpfp computes the `header` fingerprint component.
//
// An empty header order has two meanings, and Order.Exact tells them apart.
// Without Exact it means that no order was captured, so the sorted names of
// the request's headers stand in for it. With Exact it is the order itself:
// there are no names to report, and nothing stands in for them.
package httpfp

import (
	"net/http"
	"sort"
	"strings"
)

// Order is a header order as an input to the `header` component.
type Order struct {
	// Names are the header names in wire order. Pseudo headers may be present.
	Names []string
	// Exact says that Names is the order even when it is empty.
	Exact bool
}

// EffectiveOrder returns the header names of o without empty names and pseudo
// headers. When o is not exact and has no names it falls back to SortedNames
// so output stays deterministic. The result is never nil.
func EffectiveOrder(r *http.Request, o Order) []string {
	names := o.Names
	if !o.Exact && len(names) == 0 {
		names = SortedNames(r, nil)
	}
	out := make([]string, 0, len(names))
	for _, h := range names {
		if h != "" && !strings.HasPrefix(h, ":") {
			out = append(out, h)
		}
	}
	return out
}

// SortedNames returns the canonical keys of r.Header in sorted order, without
// those for which skip returns true. A nil skip keeps every name.
func SortedNames(r *http.Request, skip func(name string) bool) []string {
	out := make([]string, 0, len(r.Header))
	for k := range r.Header {
		if skip == nil || !skip(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

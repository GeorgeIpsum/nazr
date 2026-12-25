// Package httpfp computes the `header` fingerprint component.
package httpfp

import (
	"net/http"
	"sort"
	"strings"
)

// EffectiveOrder returns the header names in wire order without pseudo
// headers. When no capture is available (headerOrder empty) it falls back to
// the sorted canonical keys of r.Header so output stays deterministic.
func EffectiveOrder(r *http.Request, headerOrder []string) []string {
	out := make([]string, 0, len(headerOrder))
	for _, h := range headerOrder {
		if h != "" && !strings.HasPrefix(h, ":") {
			out = append(out, h)
		}
	}
	if len(headerOrder) == 0 {
		for k := range r.Header {
			out = append(out, k)
		}
		sort.Strings(out)
	}
	return out
}

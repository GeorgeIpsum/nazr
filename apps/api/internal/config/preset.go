package config

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// presets maps a preset name to the values it supplies, keyed by variable
// name and written as the environment would write them. A preset is a table
// of values for the proxied-mode variables and nothing else. Adding one takes
// an entry here, its table in docs/configuration.md and a case in preset_test.go.
var presets = map[string]map[string]string{
	"cloudfront": {
		"NAZR_JA4_HEADER":          "CloudFront-Viewer-JA4-Fingerprint",
		"NAZR_JA3_HEADER":          "CloudFront-Viewer-JA3-Fingerprint",
		"NAZR_HEADER_ORDER_HEADER": "CloudFront-Viewer-Header-Order",
		"NAZR_HEADER_COUNT_HEADER": "CloudFront-Viewer-Header-Count",
		"NAZR_CLIENT_ADDR_HEADER":  "CloudFront-Viewer-Address",
		"NAZR_EDGE_TLS_HEADER":     "CloudFront-Viewer-TLS",
		"NAZR_PROXY_STRIP_HEADERS": "x-forwarded-*,x-amzn-*,x-amz-cf-id,via,cloudfront-*",
		"NAZR_PROXY_HASH_TLS":      "false",
	},
}

func knownPreset(name string) bool {
	_, ok := presets[name]
	return ok
}

// applyPreset fills the variables that are absent or empty in environ from the
// preset's table. It applies only in proxied mode. A strip list taken from the
// table also gets the name of each edge header that is enabled.
func applyPreset(c *Config, environ map[string]string) {
	if c.TLSMode != "proxied" || !knownPreset(c.ProxyPreset) {
		return
	}
	table := presets[c.ProxyPreset]
	unset := func(key string) bool { return strings.TrimSpace(environ[key]) == "" }
	v := reflect.ValueOf(c).Elem()
	for i := range v.NumField() {
		key := v.Type().Field(i).Tag.Get("env")
		if value, ok := table[key]; ok && unset(key) {
			setField(v.Field(i), key, value)
		}
	}
	if _, ok := table["NAZR_PROXY_STRIP_HEADERS"]; !ok || !unset("NAZR_PROXY_STRIP_HEADERS") {
		return
	}
	for _, h := range c.edgeHeaders() {
		if name := strings.ToLower(strings.TrimSpace(*h.field)); name != "" && !slices.Contains(c.ProxyStripHeaders, name) {
			c.ProxyStripHeaders = append(c.ProxyStripHeaders, name)
		}
	}
}

// setField parses a preset table value by the field's type. The tables are
// constants, so a value that does not parse is a programming error.
func setField(f reflect.Value, key, value string) {
	switch f.Interface().(type) {
	case string:
		f.SetString(value)
	case bool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			panic(fmt.Sprintf("config: preset value for %s: %v", key, err))
		}
		f.SetBool(b)
	case []string:
		f.Set(reflect.ValueOf(cleanList(strings.Split(value, ","))))
	default:
		panic(fmt.Sprintf("config: preset value for %s: unsupported type %s", key, f.Type()))
	}
}

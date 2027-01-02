package config

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// envExamplePath is the compose environment template, from this package.
const envExamplePath = "../../../../deploy/compose/.env.example"

// TestEnvExampleListsEveryVariable fails when a NAZR_* variable that Config
// reads has no assignment line, commented out or not, in the compose
// .env.example. docs/deploy-compose.md says the file lists every variable.
func TestEnvExampleListsEveryVariable(t *testing.T) {
	data, err := os.ReadFile(envExamplePath)
	if err != nil {
		t.Fatalf("read the compose .env.example: %v", err)
	}
	listed := map[string]bool{}
	assign := regexp.MustCompile(`^#?\s*(NAZR_[A-Z0-9_]+)=`)
	for line := range strings.Lines(string(data)) {
		if m := assign.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			listed[m[1]] = true
		}
	}
	typ := reflect.TypeFor[Config]()
	read := 0
	for i := range typ.NumField() {
		name := typ.Field(i).Tag.Get("env")
		if name == "" {
			continue
		}
		if !strings.HasPrefix(name, "NAZR_") {
			t.Errorf("field %s: env tag %q is not a NAZR_ name", typ.Field(i).Name, name)
			continue
		}
		read++
		if !listed[name] {
			t.Errorf("%s (Config.%s) has no line in deploy/compose/.env.example", name, typ.Field(i).Name)
		}
	}
	if read == 0 {
		t.Fatal("Config has no env tags: the test reads the wrong type")
	}
}

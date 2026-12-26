package install

import (
	"os"
	"strings"
	"testing"
)

func TestInstallDDL(t *testing.T) {
	script, err := os.ReadFile("gen_schema.py")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range tableDDL {
		if strings.Contains(item.SQL, "\\n") || !strings.Contains(item.SQL, "\n") {
			t.Errorf("%s: invalid escaped DDL newline", item.Name)
		}
		if !strings.Contains(string(script), "\""+item.Name+"\"") {
			t.Errorf("%s missing from generator", item.Name)
		}
	}
}

package deploys

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadJSONSurrogates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d.json")
	if err := os.WriteFile(p, []byte(`{"deploys":[],"note":"\ud83d\udea8"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(p); err != nil {
		t.Error(err)
	}
}

package incident

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadJSONSurrogates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "i.json")
	if err := os.WriteFile(p, []byte(`{"incidents":[{"id":"1","title":"down \ud83d\udea8","start":"2026-01-01T00:00:00Z","end":"2026-01-01T01:00:00Z"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if in, err := Load(p); err != nil || len(in) != 1 || in[0].Title != "down 🚨" {
		t.Errorf("%+v %v", in, err)
	}
}

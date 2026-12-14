package main

import (
	"os"
	"strings"
	"testing"
)

// TestStatusWordsInLib holds lib.sh's status-words block to
// status-words.sh, past its header: the backtest recipe reads the words
// from its own lines, so that a repository's copy needs only lib.sh,
// safe-path.sh and the host's script, and the watch reads them from
// status-words.sh. The two must say the same.
func TestStatusWordsInLib(t *testing.T) {
	words, err := os.ReadFile("../../recipes/backtest/status-words.sh")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := os.ReadFile("../../recipes/backtest/lib.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(words), "\n\n")
	if !ok {
		t.Fatal("status-words.sh: no blank line after its header")
	}
	const start, end = "# status-words:start\n", "# status-words:end\n"
	_, rest, ok := strings.Cut(string(lib), start)
	if !ok {
		t.Fatalf("lib.sh: no %q", start)
	}
	block, _, ok := strings.Cut(rest, end)
	if !ok {
		t.Fatalf("lib.sh: no %q", end)
	}
	if block != strings.TrimRight(body, "\n")+"\n" {
		t.Errorf("lib.sh's status-words block differs from status-words.sh past its header: change both")
	}
	if strings.Contains(string(lib), `. "$here/status-words.sh"`) {
		t.Errorf("lib.sh sources status-words.sh: a repository's copy would need a fourth file")
	}
}

package serve

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A recipe compares what it read with MAX_BYTES by "[ -gt ]", which fails,
// and so caps nothing, on a number the shell can't hold: each recipe takes
// a positive one of at most 18 digits and refuses the rest.
func TestRecipeMaxBytesValue(t *testing.T) {
	needTools(t)
	parallel(t)
	scripts, err := filepath.Glob(filepath.Join("..", "..", "recipes", "*", "*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// From the assignment to the end of its check.
	check := regexp.MustCompile(`(?ms)^max_bytes=\$\{MAX_BYTES:-268435456\}\n.*?(?:^esac$|^number MAX_BYTES [^\n]*\n(?:case [^\n]*\n(?:.*?\n)?esac$)?)`)
	const stubs = `set -eu
die() { printf '%s\n' "$1" >&2; exit 1; }
say() { printf '%s\n' "$1" >&2; }
number() { case $2 in '' | *[!0-9]*) say "$1 is a number"; exit 1 ;; esac; }
`
	n := 0
	for _, script := range scripts {
		b, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "\nmax_bytes=") {
			continue
		}
		n++
		block := check.FindString(string(b))
		if block == "" {
			t.Errorf("%s: MAX_BYTES isn't checked where it is read", script)
			continue
		}
		for _, sh := range []string{"sh", "dash"} {
			path, err := exec.LookPath(sh)
			if err != nil {
				continue
			}
			for value, ok := range map[string]bool{
				"": true, "1": true, "268435456": true, "999999999999999999": true,
				"0": false, "00": false, "-1": false, "1e9": false, "9223372036854775808": false, "99999999999999999999": false,
			} {
				cmd := exec.Command(path, "-c", stubs+block+"\n[ 2 -gt \"$max_bytes\" ] || :\necho taken\n")
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "MAX_BYTES=" + value}
				out, err := cmd.CombinedOutput()
				if taken := err == nil && strings.TrimSpace(string(out)) == "taken"; taken != ok || !ok && !strings.Contains(string(out), "MAX_BYTES") {
					t.Errorf("%s, %s, MAX_BYTES=%q: taken %t, want %t\n%s", script, sh, value, taken, ok, out)
				}
			}
		}
	}
	if n < 20 {
		t.Errorf("only %d recipes read MAX_BYTES", n)
	}
}

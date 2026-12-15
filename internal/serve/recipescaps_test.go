package serve

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A recipe compares what it read with MAX_BYTES, and the pages it asked for
// with MAX_PAGES, by "[ -gt ]" and "[ -le ]": the first fails, and so caps
// nothing, on a number the shell can't hold. Each recipe takes a positive
// one of at most 18 digits and refuses the rest.
func TestRecipeCapValues(t *testing.T) {
	needTools(t)
	parallel(t)
	scripts, err := filepath.Glob(filepath.Join("..", "..", "recipes", "*", "*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	const stubs = `set -eu
die() { printf '%s\n' "$1" >&2; exit 1; }
say() { printf '%s\n' "$1" >&2; }
number() { case $2 in '' | *[!0-9]*) say "$1 is a number"; exit 1 ;; esac; }
`
	for limit, least := range map[string]int{"MAX_BYTES": 20, "MAX_PAGES": 19} {
		assigned := regexp.MustCompile(`(?m)^(\w+)=\$\{` + limit + `:-\d+\}\n`)
		n := 0
		for _, script := range scripts {
			b, err := os.ReadFile(script)
			if err != nil {
				t.Fatal(err)
			}
			m := assigned.FindSubmatch(b)
			if m == nil {
				continue
			}
			// The watch's MAX_PAGES is range-checked (1 to 1000) by number_in,
			// which refuses what the shell can't hold along with the rest.
			if regexp.MustCompile(`(?m)^` + string(m[1]) + `=\$\{` + limit + `:-\d+\}\nnumber_in ` + limit).Match(b) {
				continue
			}
			n++
			// From the assignment to the end of its check.
			block := regexp.MustCompile(`(?ms)^` + string(m[1]) + `=\$\{` + limit + `:-\d+\}\n.*?(?:^esac$|^number ` + limit +
				` [^\n]*\n(?:case [^\n]*\n(?:.*?\n)?esac$)?)`).FindString(string(b))
			if block == "" {
				t.Errorf("%s: %s isn't checked where it is read", script, limit)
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
					cmd := exec.Command(path, "-c", stubs+block+"\n[ 2 -gt \"$"+string(m[1])+"\" ] || :\necho taken\n")
					cmd.Env = []string{"PATH=" + os.Getenv("PATH"), limit + "=" + value}
					out, err := cmd.CombinedOutput()
					if taken := err == nil && strings.TrimSpace(string(out)) == "taken"; taken != ok || !ok && !strings.Contains(string(out), limit) {
						t.Errorf("%s, %s, %s=%q: taken %t, want %t\n%s", script, sh, limit, value, taken, ok, out)
					}
				}
			}
		}
		if n < least {
			t.Errorf("only %d recipes read %s", n, limit)
		}
	}
}

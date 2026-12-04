package serve

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// reportOfServe runs the recipe's report_of_serve (recipes/backtest/lib.sh,
// the function alone) on the Markdown of serve's answer, and gives what it
// says: the Markdown it keeps, and how many lines it leaves out.
func reportOfServe(t *testing.T, md string) (kept string, leaving int, unusable bool) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	lib, err := os.ReadFile(filepath.Join("..", "..", "recipes", "backtest", "lib.sh"))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(lib), "\nreport_of_serve() {")
	end := strings.Index(string(lib)[start:], "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("no report_of_serve in lib.sh")
	}
	fn := string(lib)[start : start+end+3]
	dir := t.TempDir()
	ans, _ := json.Marshal(map[string]any{"state": "done", "markdown": md})
	if err := os.WriteFile(filepath.Join(dir, "serve.out"), ans, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "tmp="+dir+"\n"+fn+"\nreport_of_serve")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("report_of_serve: %v", err)
	}
	var r struct {
		Markdown string
		Leaving  int
		Unusable bool
		Left     []string
	}
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if r.Leaving > 0 {
		t.Logf("left out: %q", r.Left)
	}
	return r.Markdown, r.Leaving, r.Unusable
}

// What serve writes, with the weeks, the room and the sweep in its summary
// line and in the comment, is what the recipe keeps: not refused whole for
// the nested objects of its summary, nor a line of its own cut for a quote,
// an arrow or a <summary> of its own.
func TestBacktestRecipeKeepsServeMarkdown(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	for name, more := range map[string]map[string]any{
		"plain":     {},
		"by_week":   {"by_week": true},
		"intervals": {"intervals": true},
		"room":      {"room": true},
		"sweep":     {"sweep": true},
		"all":       {"by_week": true, "intervals": true, "room": true, "sweep": true},
	} {
		more["days"] = 3
		md, _ := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), more))
		kept, leaving, unusable := reportOfServe(t, md)
		if unusable || leaving != 0 || kept != md {
			t.Errorf("%s: unusable %t, leaving %d lines of what serve wrote:\n%s\nkept:\n%s", name, unusable, leaving, md, kept)
		}
		switch name {
		case "room":
			if !strings.Contains(kept, "a \"for\" one step longer") {
				t.Errorf("room: no room in\n%s", kept)
			}
		case "sweep":
			if !strings.Contains(kept, "<summary>Around a changed rule (") || !strings.Contains(kept, "←") {
				t.Errorf("sweep: no sweep in\n%s", kept)
			}
		}
	}
}

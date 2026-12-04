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
	// The one incident, which serve's summary line names with capitals in
	// its id (INC-1): caught both ways, lost where the run is held to the
	// incidents, and unchanged where nothing that decides when a rule fires
	// differs.
	lost := strings.Replace(errorsRule, "for: 2m", "for: 3h", 1)
	same := strings.Replace(errorsRule, "labels: {severity: page}", "labels: {severity: page}\n        annotations: {summary: x}", 1)
	for name, c := range map[string]struct {
		after string
		more  map[string]any
		line  string
	}{
		"incident caught both": {longer, map[string]any{"days": 3, "incident": "INC-1"}, "Caught both ways"},
		"incident lost":        {lost, map[string]any{"days": 3, "incident": "INC-1", "fail_missed": true}, "Lost: "},
		"incident unchanged":   {same, map[string]any{"days": 3, "incident": "INC-1"}, ""},
	} {
		md, _ := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(c.after), c.more))
		if !strings.Contains(strings.SplitN(md, "\n", 2)[0], `"incident":{"id":"INC-1"`) {
			t.Errorf("%s: no incident in the summary line of\n%s", name, md)
		}
		kept, leaving, unusable := reportOfServe(t, md)
		if unusable || leaving != 0 || kept != md {
			t.Errorf("%s: unusable %t, leaving %d lines of what serve wrote:\n%s\nkept:\n%s", name, unusable, leaving, md, kept)
		}
		if !strings.Contains(kept, c.line) {
			t.Errorf("%s: no %q in\n%s", name, c.line, kept)
		}
	}
}

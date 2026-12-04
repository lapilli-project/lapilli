package serve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// incidentSection is the Markdown of the one incident's section, from its
// heading to the next.
func incidentSection(t *testing.T, md string) string {
	t.Helper()
	i := strings.Index(md, "#### `INC-1`")
	if i < 0 {
		t.Fatalf("no section of INC-1 in\n%s", md)
	}
	rest := md[i+1:]
	if j := strings.Index(rest, "\n####"); j >= 0 {
		rest = rest[:j]
	}
	return md[i:i+1] + rest
}

// keptByTheRecipe says the recipe keeps md as serve wrote it.
func keptByTheRecipe(t *testing.T, name, md string) {
	t.Helper()
	if kept, leaving, unusable := reportOfServe(t, md); unusable || leaving != 0 || kept != md {
		t.Errorf("%s: unusable %t, leaving %d lines of what serve wrote:\n%s\nkept:\n%s", name, unusable, leaving, md, kept)
	}
}

// incidentOf is the incident_change of a backtest's report.
func incidentOf(t *testing.T, rep map[string]any) map[string]any {
	t.Helper()
	ic, _ := rep["incident_change"].(map[string]any)
	if ic == nil {
		t.Fatalf("no incident_change in %v", rep)
	}
	return ic
}

// A backtest of one incident replays the rules that differ alone: the rules
// the change leaves alone are on both sides of its view as serve judged them,
// so its line and its rows are true. Adding a rule that never fires leaves
// the incident caught by the rules left alone on both sides, not "missed
// both ways"; a rule that loses it while another left alone still catches it
// is caught both ways, with the rows to show it.
func TestBacktestIncidentCountsTheRulesLeftAlone(t *testing.T) {
	parallel(t)
	nothing := "      - alert: Nothing\n        expr: nothing > 1\n        for: 2m\n"
	lost := strings.Replace(errorsRule, "for: 2m", "for: 3h", 1)
	one := map[string]any{"days": 3, "incident": "INC-1"}
	b := btServing(t, rulesOf(errorsRule, moreErrorsRule))

	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule, moreErrorsRule), rulesOf(errorsRule, moreErrorsRule, nothing), one))
	keptByTheRecipe(t, "a rule added that never fires", md)
	sec := incidentSection(t, md)
	if strings.Contains(sec, "Missed both") || !strings.Contains(sec, "Caught both ways: the first catch comes as soon.") {
		t.Errorf("a rule added that never fires, the rules left alone catching it:\n%s", sec)
	}
	for _, side := range []string{"Before the change", "After the change"} {
		if !strings.Contains(sec, "| "+side+" | `Errors` +1m, `MoreErrors` +4m |") {
			t.Errorf("%s doesn't hold the rules left alone:\n%s", side, sec)
		}
	}
	if !strings.Contains(sec, "The rules left alone weren't replayed: their catches of this incident are as lapilli serve last judged them") {
		t.Errorf("no footer saying how the rules left alone are held:\n%s", sec)
	}
	if ic := incidentOf(t, rep); ic["change"] != "caught_both" || ic["left_alone"] != "judged" {
		t.Errorf("incident_change %v", ic)
	}

	md, rep = b.done(t, b.plain, btBody(rulesOf(errorsRule, moreErrorsRule), rulesOf(lost, moreErrorsRule), one))
	sec = incidentSection(t, md)
	if !strings.Contains(sec, "Caught both ways: the first catch comes 3m later after the change.") ||
		!strings.Contains(sec, "| Before the change | `Errors` +1m, `MoreErrors` +4m |") || !strings.Contains(sec, "| After the change | `MoreErrors` +4m |") {
		t.Errorf("Errors loses it, MoreErrors left alone still catches it:\n%s", sec)
	}
	if sum, _ := rep["summary"].(map[string]any); sum["incident"].(map[string]any)["change"] != "caught_both" {
		t.Errorf("summary %v", sum)
	}
}

// What the record can't settle is replayed, and its catches come with how
// soon: a rule left alone that serve doesn't run is on both sides with its
// delay.
func TestBacktestIncidentCountsAReplayedRuleLeftAlone(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	lost := strings.Replace(errorsRule, "for: 2m", "for: 3h", 1)
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule, elsewhereRule), rulesOf(lost, elsewhereRule), map[string]any{"days": 3, "incident": "INC-1"}))
	sec := incidentSection(t, md)
	if !strings.Contains(sec, "| Before the change | `Errors` +1m, `Elsewhere` +4m |") || !strings.Contains(sec, "| After the change | `Elsewhere` +4m |") ||
		!strings.Contains(sec, "Caught both ways: the first catch comes 3m later") {
		t.Errorf("a rule left alone that serve doesn't run, replayed:\n%s", sec)
	}
	if ic := incidentOf(t, rep); ic["change"] != "caught_both" || ic["left_alone"] != "judged" {
		t.Errorf("incident_change %v", ic)
	}
}

// Where the rules left alone can't be read for the incident, the section
// says only the catches of the rules that differ are shown, and says nothing
// of the incident being missed both ways or caught as soon: a rule left
// alone that couldn't be replayed may have caught it on both sides.
func TestBacktestIncidentSaysWhenTheRulesLeftAloneAreNotKnown(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	for name, c := range map[string]struct{ before, after, line string }{
		"missed both ways": {quietRule, strings.Replace(quietRule, "for: 5m", "for: 6m", 1), "Not known: what the rules left alone did about it isn't known"},
		"caught both ways": {errorsRule, strings.Replace(errorsRule, "for: 2m", "for: 4m", 1), "Caught both ways: how much sooner or later the first catch comes isn't known"},
	} {
		md, rep := b.done(t, b.plain, btBody(rulesOf(c.before, brokenRule), rulesOf(c.after, brokenRule), map[string]any{"days": 3, "incident": "INC-1"}))
		keptByTheRecipe(t, name, md)
		sec := incidentSection(t, md)
		if !strings.Contains(sec, c.line) || strings.Contains(sec, "Missed both") || strings.Contains(sec, "as soon") ||
			!strings.Contains(sec, "Only the catches of the rules that differ are shown: what the rules left alone did about this incident isn't known.") {
			t.Errorf("%s:\n%s", name, sec)
		}
		ic := incidentOf(t, rep)
		if ic["left_alone"] != "not_known" || ic["sooner_ns"] != nil {
			t.Errorf("%s: incident_change %v", name, ic)
		}
	}
}

// The hours of one incident reach before it and past it, where other
// incidents are: a backtest of one says nothing of them, and nothing of
// where its hours end, which says when it ended.
func TestBacktestIncidentSaysNothingOfOtherIncidentsNorItsEnd(t *testing.T) {
	parallel(t)
	b := btServer(t, nil, "", func(c *Config) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "rules"), 0o755)
		os.WriteFile(filepath.Join(dir, "rules", "shop.yaml"), []byte(rulesOf(errorsRule, moreErrorsRule)), 0o644)
		c.RulesPath = filepath.Join(dir, "rules")
		c.Incidents = filepath.Join(dir, "incidents.yaml")
		os.WriteFile(c.Incidents, []byte("incidents:\n"+
			"  - {id: INC-0, title: Earlier, start: 2026-11-02T05:20:00Z, end: 2026-11-02T05:50:00Z, labels: {service: checkout}}\n"+
			"  - {id: INC-1, title: Checkout down, start: 2026-11-02T06:01:00Z, end: 2026-11-02T06:40:00Z, labels: {service: checkout}}\n"), 0o644)
	})
	lost := strings.Replace(errorsRule, "for: 2m", "for: 3h", 1)
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule, moreErrorsRule), rulesOf(lost, moreErrorsRule), map[string]any{"days": 3, "incident": "INC-1", "fail_missed": true}))
	if strings.Contains(md, "INC-0") {
		t.Errorf("another incident in the comment:\n%s", md)
	}
	js := jsonOf(rep)
	if strings.Contains(js, "INC-0") {
		t.Errorf("another incident in the report: %s", js)
	}
	if sum, _ := rep["summary"].(map[string]any); sum["incidents"] != float64(1) {
		t.Errorf("summary %v", sum)
	}
	// Its hours end at 06:40 and a pad after: neither in the comment nor in
	// the report, which hold where it started alone.
	if strings.Contains(js, `"to"`) || strings.Contains(md, "→ 2026") {
		t.Errorf("where its hours end is said:\n%s\n%s", md, js)
	}
	if ic := incidentOf(t, rep); ic["to"] != nil || ic["incident"].(map[string]any)["start"] == nil {
		t.Errorf("incident_change %v", ic)
	}
}

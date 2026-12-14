package replaydiff

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/rules"
)

var every = flag.Duration("every", time.Minute, "the evaluation interval of a group that gives none")

// Rule is one alerting rule of the public rule sets: as its file writes it,
// which is what promtool is given, and as Lapilli's reader reads it, which is
// what is replayed.
type Rule struct {
	Set, File, Group      string
	Alert, Expr           string
	For, Keep             time.Duration
	Interval, QueryOffset time.Duration
	Limit                 int
	Labels, GroupLabels   map[string]string
	Lapilli               rules.Rule
}

// Every is how often the rule is evaluated: its group's interval, or the
// server's evaluation_interval, which these files don't say: -every,
// Prometheus's default of 1m unless given.
func (r Rule) Every() time.Duration {
	if r.Interval > 0 {
		return r.Interval
	}
	return *every
}

type ruleFile struct {
	Groups []struct {
		Name        string            `yaml:"name"`
		Interval    model.Duration    `yaml:"interval"`
		QueryOffset model.Duration    `yaml:"query_offset"`
		Limit       int               `yaml:"limit"`
		Labels      map[string]string `yaml:"labels"`
		Rules       []struct {
			Alert         string            `yaml:"alert"`
			Expr          string            `yaml:"expr"`
			For           model.Duration    `yaml:"for"`
			KeepFiringFor model.Duration    `yaml:"keep_firing_for"`
			Labels        map[string]string `yaml:"labels"`
		} `yaml:"rules"`
	} `yaml:"groups"`
}

// Load reads every alerting rule of the rule sets under dir.
func Load(dir string) ([]Rule, error) {
	var out []Rule
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var here []Rule
		rel, _ := filepath.Rel(dir, path)
		set, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		for {
			var f ruleFile
			if err := dec.Decode(&f); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			for _, g := range f.Groups {
				for _, r := range g.Rules {
					if r.Alert == "" {
						continue
					}
					here = append(here, Rule{Set: set, File: rel, Group: g.Name, Alert: r.Alert, Expr: strings.TrimSpace(r.Expr),
						For: time.Duration(r.For), Keep: time.Duration(r.KeepFiringFor), Interval: time.Duration(g.Interval),
						QueryOffset: time.Duration(g.QueryOffset), Limit: g.Limit, Labels: r.Labels, GroupLabels: g.Labels})
				}
			}
		}
		if len(here) == 0 {
			return nil
		}
		read, err := rules.Load(path)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if len(read) != len(here) {
			return fmt.Errorf("%s: Lapilli reads %d alert rules, the file holds %d", rel, len(read), len(here))
		}
		for i := range here {
			here[i].Lapilli = read[i]
		}
		out = append(out, here...)
		return nil
	})
	return out, err
}

// templated are the labels of a rule written with a template, which the
// comparison passes over, as --check-replay does.
func (r Rule) templated() map[string]bool {
	out := map[string]bool{}
	for _, l := range []map[string]string{r.GroupLabels, r.Labels} {
		for k, v := range l {
			if strings.Contains(v, "{{") {
				out[k] = true
			}
		}
	}
	return out
}

// file is the rule as a rule file of its own, without what decides nothing
// of when it fires: its annotations and templated labels.
func (r Rule) file() ([]byte, error) {
	skip := r.templated()
	plain := func(l map[string]string) map[string]string {
		l = maps.Clone(l)
		for k := range skip {
			delete(l, k)
		}
		return l
	}
	rule := map[string]any{"alert": r.Alert, "expr": r.Expr, "labels": plain(r.Labels)}
	if r.For > 0 {
		rule["for"] = model.Duration(r.For).String()
	}
	if r.Keep > 0 {
		rule["keep_firing_for"] = model.Duration(r.Keep).String()
	}
	group := map[string]any{"name": r.Group, "rules": []any{rule}, "labels": plain(r.GroupLabels)}
	if r.Interval > 0 {
		group["interval"] = model.Duration(r.Interval).String()
	}
	if r.QueryOffset > 0 {
		group["query_offset"] = model.Duration(r.QueryOffset).String()
	}
	if r.Limit > 0 {
		group["limit"] = r.Limit
	}
	return yaml.Marshal(map[string]any{"groups": []any{group}})
}

package rules

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// promFile is a Prometheus rule file as its own format has it
// (prometheus/model/rulefmt), read apart from Lapilli's reader.
type promFile struct {
	Groups []struct {
		Name        string            `yaml:"name"`
		Interval    string            `yaml:"interval"`
		QueryOffset string            `yaml:"query_offset"`
		Limit       int               `yaml:"limit"`
		Labels      map[string]string `yaml:"labels"`
		Rules       []struct {
			Record        string            `yaml:"record"`
			Alert         string            `yaml:"alert"`
			Expr          string            `yaml:"expr"`
			For           string            `yaml:"for"`
			KeepFiringFor string            `yaml:"keep_firing_for"`
			Labels        map[string]string `yaml:"labels"`
			Annotations   map[string]string `yaml:"annotations"`
		} `yaml:"rules"`
	} `yaml:"groups"`
}

var ruleSetDurationRE = regexp.MustCompile(`^(?:(\d+)y)?(?:(\d+)w)?(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?(?:(\d+)ms)?$`)

// ruleSetDuration is model.ParseDuration.
func ruleSetDuration(t *testing.T, s string) time.Duration {
	t.Helper()
	if s == "" || s == "0" {
		return 0
	}
	m := ruleSetDurationRE.FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("%q isn't a duration of Prometheus's", s)
	}
	var d time.Duration
	for i, u := range []time.Duration{365 * 24 * time.Hour, 7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second, time.Millisecond} {
		if m[i+1] != "" {
			n, err := strconv.Atoi(m[i+1])
			if err != nil {
				t.Fatal(err)
			}
			d += time.Duration(n) * u
		}
	}
	return d
}

var ruleSets = filepath.Join("..", "..", "test", "rulesets", "files")

// TestRuleSetsRead: every file of the public rule sets is read, and every
// alerting and recording rule of each with its group's interval,
// query_offset, limit and labels, and its own for, keep_firing_for, labels
// and annotations.
func TestRuleSetsRead(t *testing.T) {
	files, alerts, recorded := 0, 0, 0
	err := filepath.WalkDir(ruleSets, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var want []promFile
		n := 0
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		for {
			var f promFile
			if err := dec.Decode(&f); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			want = append(want, f)
			for _, g := range f.Groups {
				n += len(g.Rules)
			}
		}
		if n == 0 {
			return nil // a file of comments, as one of awesome's is
		}
		files++
		rs, docs, err := Read(path)
		var rec []Recording
		if err == nil {
			_, err = FromDocsRecorded(context.Background(), docs, &rec)
		}
		// A file of recording rules alone holds no alert rule, which is
		// refused: it is read for what it records, beside the others.
		if errors.Is(err, errNoRules) {
			rs = nil
			_, err = parse(b, &rec)
			if errors.Is(err, errNoRules) {
				err = nil
			}
		}
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		for _, f := range want {
			for _, g := range f.Groups {
				interval, offset := ruleSetDuration(t, g.Interval), ruleSetDuration(t, g.QueryOffset)
				for _, w := range g.Rules {
					labels := map[string]string{}
					maps.Copy(labels, g.Labels)
					maps.Copy(labels, w.Labels)
					if w.Record != "" {
						recorded++
						if len(rec) == 0 {
							t.Errorf("%s: %s wasn't read", path, w.Record)
							continue
						}
						r := rec[0]
						rec = rec[1:]
						if r.Record != w.Record || r.Group != g.Name || r.Expr != strings.TrimSpace(w.Expr) || !maps.Equal(r.Labels, labels) ||
							r.Interval != interval || r.QueryOffset != offset || r.Limit != g.Limit {
							t.Errorf("%s: recording rule %s read as %+v", path, w.Record, r)
						}
						continue
					}
					alerts++
					if len(rs) == 0 {
						t.Errorf("%s: %s wasn't read", path, w.Alert)
						continue
					}
					r := rs[0]
					rs = rs[1:]
					own := maps.Clone(r.GroupLabels)
					if own == nil {
						own = map[string]string{}
					}
					maps.Copy(own, r.Labels)
					if r.AlertName() != w.Alert || r.Group != g.Name || r.Expr != strings.TrimSpace(w.Expr) || !maps.Equal(own, labels) ||
						r.For != ruleSetDuration(t, w.For) || r.KeepFiringFor != ruleSetDuration(t, w.KeepFiringFor) ||
						r.Interval != interval || r.QueryOffset != offset || r.Limit != g.Limit || r.Unsupported != "" || !r.Prometheus {
						t.Errorf("%s: alert rule %s read as %+v", path, w.Alert, r)
					}
					said := maps.Clone(r.Says.Annotations)
					if said == nil {
						said = map[string]string{}
					}
					for k, v := range map[string]string{"summary": r.Says.Summary, "description": r.Says.Description} {
						if v != "" {
							said[k] = v
						}
					}
					annotations := maps.Clone(w.Annotations)
					maps.DeleteFunc(annotations, func(_, v string) bool { return v == "" })
					if !maps.Equal(said, annotations) {
						t.Errorf("%s: %s says %q, its file %q", path, w.Alert, slices.Sorted(maps.Keys(said)), slices.Sorted(maps.Keys(annotations)))
					}
				}
			}
		}
		if len(rs) > 0 || len(rec) > 0 {
			t.Errorf("%s: %d alert rules and %d recording rules read that it doesn't hold", path, len(rs), len(rec))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// And the whole directory, as --rules takes one.
	all, err := Load(ruleSets)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != alerts {
		t.Errorf("the directory read as %d alert rules, its files as %d", len(all), alerts)
	}
	t.Logf("%d files, %d alert rules, %d recording rules", files, alerts, recorded)
	if alerts < 1000 {
		t.Fatalf("%d alert rules: the rule sets are not where the test looks", alerts)
	}
}

// TestRuleSetsAsListed: the files of the public rule sets are those
// sources.txt names, each as its checksum has it: none edited by hand, none
// added unlisted.
func TestRuleSetsAsListed(t *testing.T) {
	list, err := os.ReadFile(filepath.Join(ruleSets, "..", "sources.txt"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for line := range strings.Lines(string(list)) {
		if f := strings.Fields(line); len(f) == 6 && !strings.HasPrefix(f[0], "#") {
			listed[filepath.Join(ruleSets, f[0], filepath.FromSlash(f[4]))] = f[5]
		}
	}
	err = filepath.WalkDir(ruleSets, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if sum := fmt.Sprintf("%x", sha256.Sum256(b)); listed[path] != sum {
			t.Errorf("%s: SHA-256 %s, sources.txt has %q", path, sum, listed[path])
		}
		delete(listed, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for path := range listed {
		t.Errorf("%s: listed in sources.txt and not there", path)
	}
}

package rules

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Setting a key of a values file changes that one value and no other byte
// (docs/design/rendered-changes.md).
func TestSetValue(t *testing.T) {
	const file = `# team-a's alerts
alerts:
  checkout:   # checkout's
    for: 5m   # how long
    errors: "0.05"
    latency: '2'
    empty:
other: 1
`
	for _, c := range []struct {
		name, data, key, value string
		kind                   ValueKind
		add                    bool
		want                   string // "" for a refusal
		added                  bool
	}{
		{"a for", file, "alerts.checkout.for", "15m", DurationValue, false, strings.Replace(file, "for: 5m   #", "for: 15m   #", 1), false},
		{"a double-quoted number", file, "alerts.checkout.errors", "0.1", NumberValue, false, strings.Replace(file, `"0.05"`, `"0.1"`, 1), false},
		{"a single-quoted number", file, "alerts.checkout.latency", "1e+06", NumberValue, false, strings.Replace(file, `'2'`, `'1e+06'`, 1), false},
		{"an empty value", file, "alerts.checkout.empty", "3", NumberValue, false, strings.Replace(file, "empty:\n", "empty: 3\n", 1), false},
		{"a key not set", file, "alerts.checkout.keep", "1h", DurationValue, false, "", false},
		{"a key added", file, "alerts.checkout.keep", "1h", DurationValue, true, strings.Replace(file, "    empty:\n", "    empty:\n    keep: 1h\n", 1), true},
		{"a mapping added", file, "alerts.payments.for", "1h", DurationValue, true, strings.Replace(file, "    empty:\n", "    empty:\n  payments:\n    for: 1h\n", 1), true},
		{"added to an empty value", "a:\nb: 1\n", "a.x.for", "1h", DurationValue, true, "a:\n  x:\n    for: 1h\nb: 1\n", true},
		{"added at the top", "a: 1\n", "x.for", "1h", DurationValue, true, "a: 1\nx:\n  for: 1h\n", true},
		{"added to a file of nothing", "# nothing\n", "x.for", "1h", DurationValue, true, "# nothing\nx:\n  for: 1h\n", true},
		{"added with no line break at the end", "a: 1", "x", "2", NumberValue, true, "a: 1\nx: 2\n", true},
		{"a key YAML reads as a word", "a: 1\n", "on.off", "2", NumberValue, true, "a: 1\n\"on\":\n  \"off\": 2\n", true},
		{"CRLF", "x:\r\n  for: 5m\r\n", "x.for", "1h", DurationValue, false, "x:\r\n  for: 1h\r\n", false},
		{"CRLF added", "x:\r\n  for: 5m\r\n", "x.y", "1", NumberValue, true, "x:\r\n  for: 5m\r\n  \"y\": 1\r\n", true},
		{"a byte order mark", "\ufeffx: 5m\n", "x", "1h", DurationValue, false, "\ufeffx: 1h\n", false},

		{"not a duration", file, "alerts.checkout.for", "15 minutes", DurationValue, false, "", false},
		{"a template", file, "alerts.checkout.for", "{{ .Release.Name }}", DurationValue, false, "", false},
		{"a number for a duration", file, "alerts.checkout.for", "15", DurationValue, false, "", false},
		{"a duration for a number", file, "alerts.checkout.errors", "15m", NumberValue, false, "", false},
		{"infinity", file, "alerts.checkout.errors", "Inf", NumberValue, false, "", false},
		{"huge", file, "alerts.checkout.errors", "1e999", NumberValue, false, "", false},
		{"a new line", file, "alerts.checkout.for", "15m\nfoo: 1", DurationValue, false, "", false},
		{"a map for a value", file, "alerts.checkout.for", "{a: 1}", DurationValue, false, "", false},
		{"a list at the path", "x: [1]\n", "x", "1", NumberValue, false, "", false},
		{"a mapping at the path", "x: {a: 1}\n", "x", "1", NumberValue, false, "", false},
		{"into braces", "x: {a: 1}\n", "x.b", "1", NumberValue, true, "", false},
		{"an anchor", "x: &d 5m\ny: *d\n", "x", "1h", DurationValue, false, "", false},
		{"an alias", "x: &d 5m\ny: *d\n", "y", "1h", DurationValue, false, "", false},
		{"under an anchored mapping", "x: &d\n  a: 5m\ny: *d\n", "x.a", "1h", DurationValue, false, "", false},
		{"merged", "d: &d\n  for: 5m\nx:\n  <<: *d\n", "x.for", "1h", DurationValue, true, "", false},
		{"a key twice", "x: 1\nx: 2\n", "x", "3", NumberValue, false, "", false},
		{"a lone CR", "\ra:", "a.b", "1h", DurationValue, true, "", false},
		{"a line separator", "a: 1\u2028b: 2\n", "a", "3", NumberValue, false, "", false},
		{"two documents", "x: 1\n---\nx: 2\n", "x", "3", NumberValue, false, "", false},
		{"a list at the top", "- 1\n", "x", "3", NumberValue, true, "", false},
		{"a block", "x: |\n  5m\n", "x", "1h", DurationValue, false, "", false},
		{"not yaml", "x: [\n", "x", "1h", DurationValue, false, "", false},
		{"a scalar on the path", "x: 1\n", "x.y", "1", NumberValue, true, "", false},
		{"a bad key", "x: 1\n", "x.a-b", "1", NumberValue, true, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			path, err := ValuePath(c.key)
			var out []byte
			var added bool
			if err == nil {
				out, added, err = SetValue([]byte(c.data), path, c.kind, c.value, c.add)
			}
			switch {
			case c.want == "" && err == nil:
				t.Fatalf("written: %q", out)
			case c.want != "" && err != nil:
				t.Fatal(err)
			case c.want != "" && (string(out) != c.want || added != c.added):
				t.Errorf("got %q (added %v), want %q", out, added, c.want)
			}
		})
	}
}

func TestSetsValue(t *testing.T) {
	data := []byte("a:\n  b: 1\nc:\n")
	for key, want := range map[string]bool{"a.b": true, "a.c": false, "c": true, "c.d": false, "a": true, "x": false} {
		p, err := ValuePath(key)
		if err != nil {
			t.Fatal(err)
		}
		got, err := SetsValue(data, p)
		if err != nil || got != want {
			t.Errorf("%s: %v %v", key, got, err)
		}
	}
}

// Whatever SetValue writes reads as the file it was with that key set.
func FuzzSetValue(f *testing.F) {
	for _, s := range []string{"a:\n  b: 5m\n", "a:\n  b: '5m' # x\nc: 1\n", "a: {}\n", "a:\n", "\n# c\n", "a:\n  c: 1\n  d: |\n    x\ne: 2\n", "a:\r\n  b: 1\r\n"} {
		f.Add(s, "a.b", true)
		f.Add(s, "a.x.y", true)
	}
	f.Fuzz(func(t *testing.T, data, key string, add bool) {
		path, err := ValuePath(key)
		if err != nil || len(data) > 4096 {
			return
		}
		out, _, err := SetValue([]byte(data), path, DurationValue, "15m", add)
		if err != nil {
			return
		}
		var was, is map[string]any
		if err := yaml.Unmarshal(out, &is); err != nil {
			t.Fatalf("%q: wrote %q, which doesn't read: %v", data, out, err)
		}
		if err := yaml.Unmarshal([]byte(strings.TrimPrefix(data, "\ufeff")), &was); err != nil {
			return
		}
		m := is
		for _, k := range path[:len(path)-1] {
			m, _ = m[k].(map[string]any)
		}
		if m[path[len(path)-1]] != "15m" {
			t.Fatalf("%q, key %q: wrote %q, which doesn't set it", data, key, out)
		}
		for k, v := range was {
			if k != path[0] && !equalYAML(v, is[k]) {
				t.Fatalf("%q, key %q: wrote %q, which changes %q", data, key, out, k)
			}
		}
	})
}

func equalYAML(a, b any) bool {
	x, err1 := yaml.Marshal(a)
	y, err2 := yaml.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

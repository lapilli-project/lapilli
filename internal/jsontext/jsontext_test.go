package jsontext

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestForYAML(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"\ud83d\udea8 \uD83D\uDEA8"}`: `{"a":"🚨 🚨"}`,
		`{"\ud83d\udea8":1}`:                `{"🚨":1}`,
		`["\ud83d x", "\udea8", "\ud83d"]`:  `["` + "\uFFFD" + ` x", "` + "\uFFFD" + `", "` + "\uFFFD" + `"]`,
		`["\ud83d\ud83d\udea8"]`:            `["` + "\uFFFD" + `🚨"]`,
		`["\\ud83d\\udea8"]`:                `["\\ud83d\\udea8"]`, // a backslash, and text
		`["\\\ud83d\udea8\u00e9\n"]`:        `["\\🚨\u00e9\n"]`,
		"a: '\\ud83d\\udea8'":               "a: '\\ud83d\\udea8'", // YAML
		`{"a":"\ud83d\udea8"`:               `{"a":"\ud83d\udea8"`,
		`{"a":"\ud83"}`:                     `{"a":"\ud83"}`,
		"":                                  "",
		"\uFEFF" + `["\ud83d\udea8"]`:       "\uFEFF" + `["🚨"]`,
	} {
		if got := string(ForYAML([]byte(in))); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// What YAML then reads is what JSON says, but for the line breaks of YAML's own
// that JSON has as they are.
func FuzzForYAML(f *testing.F) {
	for _, s := range []string{`\ud83d\udea8`, `\ud83d`, `\\ud83d\udea8`, `\"\udea8\ud83d`, `é\u0041`, "\\ud83d\\udea8 \u0085 c"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		in := []byte(`["` + s + `"]`)
		var want []string
		if json.Unmarshal(in, &want) != nil || len(want) != 1 {
			return
		}
		out := ForYAML(in)
		breaks := strings.ContainsAny(s, "\u0085\u2028\u2029")
		var got []string
		if err := json.Unmarshal(out, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: %q %v, want %q", in, got, err, want)
		}
		var y []string
		if yaml.Unmarshal(out, &y) == nil && string(out) != string(in) && !breaks && !reflect.DeepEqual(y, want) {
			t.Fatalf("%q as YAML: %q, want %q", in, y, want)
		}
	})
}

package main

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	version = "v9.8.7"
	commit  = "0123456789abcdef0123456789abcdef01234567"
)

type input struct {
	Description        string  `yaml:"description"`
	Default            *string `yaml:"default"`
	DeprecationMessage string  `yaml:"deprecationMessage"`
}

type action struct {
	Name        string                 `yaml:"name"`
	Description string                 `yaml:"description"`
	Author      string                 `yaml:"author"`
	Branding    map[string]string      `yaml:"branding"`
	Inputs      yaml.Node              `yaml:"inputs"`
	Outputs     map[string]interface{} `yaml:"outputs"`
	Runs        struct {
		Using string `yaml:"using"`
		Steps []struct {
			Uses string    `yaml:"uses"`
			With yaml.Node `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"runs"`
}

// parse reads an action file, and its inputs' names in order.
func parse(t *testing.T, b []byte) (action, []string, map[string]input) {
	t.Helper()
	var a action
	if err := yaml.Unmarshal(b, &a); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, b)
	}
	var names []string
	ins := map[string]input{}
	for i := 0; i+1 < len(a.Inputs.Content); i += 2 {
		var in input
		if err := a.Inputs.Content[i+1].Decode(&in); err != nil {
			t.Fatal(err)
		}
		names = append(names, a.Inputs.Content[i].Value)
		ins[a.Inputs.Content[i].Value] = in
	}
	return a, names, ins
}

func recipe(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../action.yml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestGenerate(t *testing.T) {
	t.Parallel()
	src := recipe(t)
	out, err := generate(src, version, commit)
	if err != nil {
		t.Fatal(err)
	}
	want, wantNames, wantIns := parse(t, src)
	got, gotNames, gotIns := parse(t, out)

	if got.Name != want.Name || got.Description != want.Description || got.Author != want.Author ||
		!reflect.DeepEqual(got.Branding, want.Branding) || got.Name == "" {
		t.Errorf("name, description, author or branding differ: %+v", got)
	}
	var kept []string
	for _, n := range wantNames {
		if wantIns[n].DeprecationMessage == "" {
			kept = append(kept, n)
		}
	}
	if len(kept) == len(wantNames) {
		t.Error("the recipe deprecates no input: the test has nothing to leave out")
	}
	if !reflect.DeepEqual(gotNames, kept) {
		t.Fatalf("inputs %v, want %v", gotNames, kept)
	}
	for _, n := range kept {
		g, w := gotIns[n], wantIns[n]
		if g.DeprecationMessage != "" || g.Description != w.Description || !reflect.DeepEqual(g.Default, w.Default) {
			t.Errorf("input %s: %+v, want %+v", n, g, w)
		}
	}
	if d := gotIns["token"].Default; d == nil || *d != "${{ github.token }}" {
		t.Errorf("token's default is %v", d)
	}
	if d := gotIns["fail-on-error"].Default; d == nil || *d != "false" || !strings.Contains(string(out), `default: "false"`) {
		t.Errorf("fail-on-error's default is not the string false: %v", d)
	}

	if got.Runs.Using != "composite" || len(got.Runs.Steps) != 1 {
		t.Fatalf("runs: %+v", got.Runs)
	}
	step := got.Runs.Steps[0]
	if step.Uses != "lapilli-project/lapilli/recipes/backtest@"+commit {
		t.Errorf("uses %q", step.Uses)
	}
	if !strings.Contains(string(out), commit+" # "+version+"\n") {
		t.Errorf("no version comment on the uses line:\n%s", out)
	}
	var withNames, withVals []string
	for i := 0; i+1 < len(step.With.Content); i += 2 {
		withNames = append(withNames, step.With.Content[i].Value)
		withVals = append(withVals, step.With.Content[i+1].Value)
	}
	if !reflect.DeepEqual(withNames, kept) {
		t.Errorf("with %v, want %v", withNames, kept)
	}
	for i, n := range withNames {
		if withVals[i] != "${{ inputs."+n+" }}" {
			t.Errorf("with %s: %q", n, withVals[i])
		}
	}
	if !strings.HasPrefix(string(out), "# Generated from Lapilli "+version) || !strings.Contains(string(out), "/blob/"+version+"/recipes/backtest/README.md") {
		t.Errorf("header:\n%s", out)
	}
}

func TestRefused(t *testing.T) {
	t.Parallel()
	ok := "name: n\ndescription: d\nauthor: a\nbranding: {icon: x, color: y}\ninputs:\n  a-b:\n    description: d\n    default: \"\"\nruns:\n  using: composite\n  steps: []\n"
	if _, err := generate([]byte(ok), version, commit); err != nil {
		t.Fatalf("a small recipe: %v", err)
	}
	for _, c := range []struct {
		name, version, commit, recipe string
	}{
		{"bad version", "0.1.0", commit, ok},
		{"bad version suffix", "v1.2.3-rc1", commit, ok},
		{"bad commit", version, "abc", ok},
		{"upper-case commit", version, strings.ToUpper(commit), ok},
		{"outputs", version, commit, ok + "outputs:\n  x:\n    value: y\n"},
		{"not composite", version, commit, strings.Replace(ok, "composite", "node20", 1)},
		{"bad input name", version, commit, strings.Replace(ok, "a-b:", "A_b:", 1)},
		{"input name with a dot", version, commit, strings.Replace(ok, "a-b:", "a.b:", 1)},
		{"not YAML", version, commit, "a: [\n"},
	} {
		if out, err := generate([]byte(c.recipe), c.version, c.commit); err == nil {
			t.Errorf("%s: not refused:\n%s", c.name, out)
		}
	}
}

// An input's required is kept with its description and default, and
// nothing else of it (a deprecationMessage leaves the input out).
func TestRequiredKept(t *testing.T) {
	t.Parallel()
	r := "name: n\ndescription: d\nauthor: a\nbranding: {icon: x, color: y}\ninputs:\n  must:\n    description: d\n    required: true\n    default: \"\"\n  old:\n    description: o\n    deprecationMessage: gone\nruns:\n  using: composite\n  steps: []\n"
	out, err := generate([]byte(r), version, commit)
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Inputs map[string]map[string]any `yaml:"inputs"`
	}
	if err := yaml.Unmarshal(out, &w); err != nil {
		t.Fatal(err)
	}
	if got := w.Inputs["must"]; got["required"] != true || got["description"] != "d" || got["default"] != "" || len(got) != 3 {
		t.Errorf("must: %v", got)
	}
	if _, ok := w.Inputs["old"]; ok || len(w.Inputs) != 1 {
		t.Errorf("inputs: %v", w.Inputs)
	}
}

// The inputs of incidents-from, incidents-token, incidents-env and
// impact-file are in the wrapper, each passed on as the input of the
// recipe it wraps, the token as an expression no step's text holds.
func TestGenerateIncidentsInputs(t *testing.T) {
	t.Parallel()
	out, err := generate(recipe(t), version, commit)
	if err != nil {
		t.Fatal(err)
	}
	_, names, ins := parse(t, out)
	for _, n := range []string{"incidents-from", "incidents-token", "incidents-env", "impact-file"} {
		if _, ok := ins[n]; !ok {
			t.Errorf("the wrapper has no input %s (inputs: %v)", n, names)
		}
		if want := n + ": ${{ inputs." + n + " }}"; !strings.Contains(string(out), want) {
			t.Errorf("the wrapper doesn't pass %s on: want %q", n, want)
		}
	}
}

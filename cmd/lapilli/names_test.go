package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The names a job's file gives as a command line gives a flag are kept
// through every 1.x (ROADMAP.md, Toward 1.0): the inputs of the backtest
// action, and the variables a recipe's header lists. The two tests hold
// the names there are against list files in testdata/names, which are
// edited by hand, so that a line is never taken away by a tool.
//
// A recipe's header is the comment lines of a shell file from its second
// line up to the first line of code (a line that is not empty and does not
// start with #). A variable a header lists is each name at the start of a
// comment line of the form # and two to four spaces, then one name or
// several with a comma and a space between them, then a space or the
// line's end. A name is two or more capitals, digits and underscores, the
// first a capital.
//
// A name no release has had yet isn't kept yet, so its line may be taken
// out by hand in the pull request that renames it.

var recipeVariableLine = regexp.MustCompile(`^# {2,4}([A-Z][A-Z0-9_]+(?:, [A-Z][A-Z0-9_]+)*)( |$)`)

// readNameList reads a list file, and fails when its lines are not sorted
// or one is there twice.
func readNameList(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	for i := 1; i < len(lines); i++ {
		if lines[i] == lines[i-1] {
			t.Errorf("%s: %q is there twice", path, lines[i])
		} else if lines[i] < lines[i-1] {
			t.Errorf("%s: %q comes after %q: the lines are sorted", path, lines[i], lines[i-1])
		}
	}
	return lines
}

// compareNames fails for each name of kept that is not in have, and each
// name of have that is not in kept.
func compareNames(t *testing.T, kind, listFile string, kept, have []string, gone, added string) {
	t.Helper()
	for _, n := range kept {
		if !slices.Contains(have, n) {
			t.Errorf("%s %q is in %s and is no longer there. %s", kind, n, listFile, gone)
		}
	}
	for _, n := range have {
		if !slices.Contains(kept, n) {
			t.Errorf("%s %q is not in %s. %s", kind, n, listFile, added)
		}
	}
}

func TestActionInputsStable(t *testing.T) {
	b, err := os.ReadFile(backtestRecipes + "action.yml")
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		Inputs map[string]yaml.Node `yaml:"inputs"`
	}
	if err := yaml.Unmarshal(b, &action); err != nil {
		t.Fatal(err)
	}
	var have []string
	for n := range action.Inputs {
		have = append(have, n)
	}
	slices.Sort(have)
	list := "testdata/names/action-inputs.txt"
	kept := readNameList(t, list)
	compareNames(t, "input", list, kept, have,
		"A name is kept until the next major release: one renamed stays an input under its old name, with a deprecationMessage, as gcp-project does, and is added to the table in docs/upgrading.md#renamed-names.",
		"Add the line to "+list+", from where it is kept.")
}

func TestRecipeVariablesStable(t *testing.T) {
	var have []string
	err := filepath.WalkDir("../../recipes", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".sh") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel := "recipes/" + filepath.ToSlash(strings.TrimPrefix(path, "../../recipes/"))
		for i, line := range strings.Split(string(b), "\n") {
			if i == 0 {
				continue
			}
			if line != "" && !strings.HasPrefix(line, "#") {
				break
			}
			if m := recipeVariableLine.FindStringSubmatch(line); m != nil {
				for _, n := range strings.Split(m[1], ", ") {
					have = append(have, rel+" "+n)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(have)
	have = slices.Compact(have)
	list := "testdata/names/recipe-variables.txt"
	kept := readNameList(t, list)
	compareNames(t, "variable", list, kept, have,
		"A name is kept until the next major release: one renamed stays read under its old name, listed in the header as the old name of the new one, and is added to the table in docs/upgrading.md#renamed-names.",
		"Add the line to "+list+", from where it is kept.")
}

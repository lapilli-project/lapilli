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
// An old name is held as the old name of that new one: it can't be pointed
// at another, or turned back into a name of its own, without the list
// changing, and the script calls renamed OLD NEW on a line of its own.
//
// A name no release has had yet isn't kept yet, so its line may be taken
// out by hand in the pull request that renames it.

var recipeVariableLine = regexp.MustCompile(`^# {2,4}([A-Z][A-Z0-9_]+(?:, [A-Z][A-Z0-9_]+)*)( |$)`)

// A variable renamed keeps a line of its own in the header, with the old name
// where a name goes and "old name of " and the new where its words go; the
// list file's line for it has the new name as a third field.
var recipeOldNameLine = regexp.MustCompile(`^# {2,4}([A-Z][A-Z0-9_]+) +old name of ([A-Z][A-Z0-9_]+)\b`)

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
		olds := map[string]string{}
		var names []string
		for i, line := range strings.Split(string(b), "\n") {
			if i == 0 {
				continue
			}
			if line != "" && !strings.HasPrefix(line, "#") {
				break
			}
			if m := recipeOldNameLine.FindStringSubmatch(line); m != nil {
				olds[rel+" "+m[1]] = m[2]
			}
			if m := recipeVariableLine.FindStringSubmatch(line); m != nil {
				for _, n := range strings.Split(m[1], ", ") {
					names = append(names, rel+" "+n)
				}
			}
		}
		for old, now := range olds {
			if !slices.Contains(names, rel+" "+now) {
				t.Errorf("%s lists %s as the old name of %s, which its header doesn't list", rel, old, now)
			}
			oldName := strings.TrimPrefix(old, rel+" ")
			call := "\nrenamed " + oldName + " " + now + "\n"
			// Comment lines aside, the call comes before the first read of
			// either name.
			var code strings.Builder
			for _, l := range strings.Split(string(b), "\n") {
				if !strings.HasPrefix(strings.TrimSpace(l), "#") {
					code.WriteString(l + "\n")
				}
			}
			at := strings.Index("\n"+code.String(), call)
			if at < 0 {
				t.Errorf("%s lists %s as the old name of %s and doesn't call %q on a line of its own", rel, old, now, strings.TrimSpace(call))
				continue
			}
			read := regexp.MustCompile(`\$\{?(` + oldName + `|` + now + `)\b`).FindStringIndex("\n" + code.String())
			if read != nil && read[0] < at {
				t.Errorf("%s reads %s or %s before it calls %q", rel, oldName, now, strings.TrimSpace(call))
			}
		}
		for _, n := range names {
			if now, ok := olds[n]; ok {
				n += " " + now
			}
			have = append(have, n)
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

// The keys of a repository in the watch's file (recipes/watch/README.md,
// the chart's serve.backtest.watch.repositories) are the backtest's
// variables by name, with the few the watch has of its own, and a values
// file holds them: the keys the watch takes, the host-specific ones, and
// each old key it still takes under a new name are held in
// testdata/names/watch-keys.txt, edited by hand. A line is a key, or an old
// key and the key it is now.
func TestWatchKeysStable(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	assigned := func(src, name string) []string {
		m := regexp.MustCompile(`(?m)^` + name + `=(?:'([^']*)'|(\S*))$`).FindStringSubmatch(src)
		if m == nil {
			t.Fatalf("no %s= line", name)
		}
		return strings.Fields(m[1] + m[2])
	}
	lib := read("../../recipes/watch/lib.sh")
	// repository and id are always there; the jq that checks the file names
	// them.
	keys := []string{"id", "repository"}
	keys = append(keys, assigned(lib, "config_flags")...)
	keys = append(keys, assigned(lib, "config_strings")...)
	hosts, err := filepath.Glob("../../recipes/watch/*.sh")
	if err != nil || len(hosts) < 2 {
		t.Fatalf("the watch's host scripts: %v, %v", hosts, err)
	}
	for _, h := range hosts {
		if strings.HasSuffix(h, "/lib.sh") {
			continue
		}
		keys = append(keys, assigned(read(h), "entry_keys")...)
	}
	var have []string
	have = append(have, keys...)
	for _, pair := range assigned(lib, "config_renamed") {
		old, now, ok := strings.Cut(pair, ":")
		if !ok || !slices.Contains(keys, now) {
			t.Errorf("config_renamed %q: want OLD:NEW, NEW a key the watch takes", pair)
			continue
		}
		have = append(have, old+" "+now)
	}
	slices.Sort(have)
	have = slices.Compact(have)
	list := "testdata/names/watch-keys.txt"
	kept := readNameList(t, list)
	compareNames(t, "watch key", list, kept, have,
		"A key is kept until the next major release: one renamed stays taken under its old name, in config_renamed of recipes/watch/lib.sh, and is added to the table in docs/upgrading.md#renamed-names.",
		"Add the line to "+list+", from where it is kept.")
}

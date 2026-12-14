package hooks

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func file(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "repositories.json")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadRepositoriesTakesFourKeysAndLeavesTheRest(t *testing.T) {
	p := file(t, `{"repositories":[
	  {"repository":"example/rules","id":4242,"PATHS":"alerts","KEY":"a","QUEUES":"main"},
	  {"repository":"Example/other","id":"77","FAIL_MISSED":true}]}`)
	got, err := ReadRepositories(p, "github")
	if err != nil {
		t.Fatal(err)
	}
	want := []Repository{{ID: "4242", Name: "example/rules", Queues: true}, {ID: "77", Name: "Example/other"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	az, err := ReadRepositories(file(t, `{"repositories":[{"repository":"rules","project":"team-a","id":"3F1C2D4E-0000-4000-8000-00000000ABCD"}]}`), "azure-devops")
	if err != nil || az[0].ID != "3f1c2d4e-0000-4000-8000-00000000abcd" || az[0].Project != "team-a" {
		t.Errorf("azure: %+v, %v", az, err)
	}
	bb, err := ReadRepositories(file(t, `{"repositories":[{"repository":"ws/rules","id":"{B5A8C0DE-0000-4000-8000-0000000000AB}"}]}`), "bitbucket")
	if err != nil || bb[0].ID != "{b5a8c0de-0000-4000-8000-0000000000ab}" {
		t.Errorf("bitbucket: %+v, %v", bb, err)
	}
}

func TestReadRepositoriesRefusesWhatTheWatchRefuses(t *testing.T) {
	big := `{"repositories":[{"repository":"a/b","id":1,"PATHS":"` + strings.Repeat("x", 70000) + `"}]}`
	many := `{"repositories":[` + strings.TrimSuffix(strings.Repeat(`{"repository":"a/b","id":1},`, 101), ",") + `]}`
	for name, s := range map[string]string{
		"not json":        `{`,
		"another key":     `{"repositories":[{"repository":"a/b","id":1}],"x":1}`,
		"none":            `{"repositories":[]}`,
		"no key":          `{}`,
		"not a list":      `{"repositories":{"a":1}}`,
		"not an object":   `{"repositories":[1]}`,
		"no id":           `{"repositories":[{"repository":"a/b"}]}`,
		"no repository":   `{"repositories":[{"id":1}]}`,
		"id a word":       `{"repositories":[{"repository":"a/b","id":"abc"}]}`,
		"id a fraction":   `{"repositories":[{"repository":"a/b","id":1.5}]}`,
		"id negative":     `{"repositories":[{"repository":"a/b","id":-1}]}`,
		"id empty":        `{"repositories":[{"repository":"a/b","id":""}]}`,
		"id 21 digits":    `{"repositories":[{"repository":"a/b","id":123456789012345678901}]}`,
		"a name with $":   `{"repositories":[{"repository":"a/$b","id":1}]}`,
		"a name no slash": `{"repositories":[{"repository":"ab","id":1}]}`,
		"a name 3 parts":  `{"repositories":[{"repository":"a/b/c","id":1}]}`,
		"a name control":  `{"repositories":[{"repository":"a/b\n","id":1}]}`,
		"past 64 KiB":     big,
		"past 100":        many,
	} {
		if _, err := ParseRepositories([]byte(s), "github"); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := ReadRepositories(filepath.Join(t.TempDir(), "none"), "github"); err == nil {
		t.Errorf("a file that isn't there was taken")
	}
	if _, err := ReadRepositories(file(t, `{"repositories":[{"repository":"a/b","id":1}]}`), "svn"); err == nil {
		t.Errorf("an unknown host was taken")
	}
	// The error says nothing of the file's text.
	_, err := ParseRepositories([]byte(`{"repositories":[{"repository":"a/b","id":"TOPSECRET"}]}`), "github")
	if err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Errorf("the error repeats the file: %v", err)
	}
}

func TestEntriesAreCheckedPerHost(t *testing.T) {
	for _, tc := range []struct {
		host, entry string
		ok          bool
	}{
		{"github", `{"repository":"o/r","id":1}`, true},
		{"gitlab", `{"repository":"g/s/p","id":1}`, true},
		{"gitlab", `{"repository":"p","id":1}`, false},
		{"gitlab", `{"repository":"g//p","id":1}`, false},
		{"gitea", `{"repository":"o/r","id":1}`, true},
		{"bitbucket", `{"repository":"w/r","id":"{ab-12}"}`, true},
		{"bitbucket", `{"repository":"w/r","id":"ab-12"}`, false},
		{"bitbucket", `{"repository":"w/r","id":"{}"}`, false},
		{"bitbucket", `{"repository":"w/r","id":"{xyz}"}`, false},
		{"azure-devops", `{"repository":"r","project":"p","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}`, true},
		{"azure-devops", `{"repository":"r","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}`, false},
		{"azure-devops", `{"repository":"r","project":"p/q","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}`, false},
		{"azure-devops", `{"repository":"r","project":"p","id":"1"}`, false},
		{"azure-devops", `{"repository":"r","project":"p%20q","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}`, false},
	} {
		_, err := ParseRepositories([]byte(`{"repositories":[`+tc.entry+`]}`), tc.host)
		if (err == nil) != tc.ok {
			t.Errorf("%s %s: err %v, want ok %v", tc.host, tc.entry, err, tc.ok)
		}
	}
}

// The watch's own entry_check, run on the same entries: the doorbell's ids
// are the watch's byte for byte, and what the watch refuses it refuses.
func TestEntriesAreTheWatchsOwn(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for host, script := range map[string]string{"github": "github.sh", "gitlab": "gitlab.sh", "gitea": "gitea.sh", "bitbucket": "bitbucket.sh", "azure-devops": "azure-devops.sh"} {
		src, err := os.ReadFile(filepath.Join("..", "..", "recipes", "watch", script))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`(?ms)^entry_check\(\) \{\n.*?^\}\n`).Find(src)
		if m == nil {
			t.Fatalf("%s: no entry_check", script)
		}
		for _, tc := range []struct{ name, id, project string }{
			{"o/r", "1", "p"}, {"o/r", "007", "p"}, {"o/r/x", "1", "p"}, {"/o/r", "1", "p"}, {"o/r/", "1", "p"}, {"o", "1", "p"},
			{"g/s/p", "12", "p"}, {"g//p", "12", "p"}, {"o/$r", "1", "p"}, {"o/r", "x", "p"}, {"o/r", "", "p"},
			{"w/r", "{AB-12}", "p"}, {"w/r", "{ab-12}", "p"}, {"w/r", "ab", "p"}, {"w/r", "{}", "p"}, {"w/r", "{g}", "p"},
			{"r", "3F1C2D4E-0000-4000-8000-00000000ABCD", "team"}, {"r", "3f1c2d4e-0000-4000-8000-00000000abcd", ""}, {"r", "3f1c", "team"}, {"r", "3f1c2d4e-0000-4000-8000-00000000abcd", "a/b"}, {"r?", "3f1c2d4e-0000-4000-8000-00000000abcd", "a"},
		} {
			script := `work=$1; name=$2; rid=$3; project=$4
mkdir -p "$work/e0"
field() { printf '%s' "$project"; }
` + string(m) + `
if entry_check 0; then
  if [ -r "$work/e0/id" ]; then cat "$work/e0/id"; else echo "$rid"; fi
else
  echo REFUSED
fi`
			out, err := exec.Command(sh, "-c", script, "sh", t.TempDir(), tc.name, tc.id, tc.project).Output()
			if err != nil {
				t.Fatalf("%s: %v", host, err)
			}
			theirs := strings.TrimSpace(string(out))
			entry := fmt.Sprintf(`{"repository":%q,"id":%q`, tc.name, tc.id)
			if host == "azure-devops" && tc.project != "" {
				entry += fmt.Sprintf(`,"project":%q`, tc.project)
			}
			got, err := ParseRepositories([]byte(`{"repositories":[`+entry+`}]}`), host)
			switch {
			case theirs == "REFUSED" && err == nil:
				t.Errorf("%s %+v: the watch refuses it, the doorbell took it", host, tc)
			case theirs != "REFUSED" && err != nil:
				t.Errorf("%s %+v: the watch takes it, the doorbell refuses: %v", host, tc, err)
			case err == nil && got[0].ID != theirs:
				t.Errorf("%s %+v: the watch keeps the id %q, the doorbell %q", host, tc, theirs, got[0].ID)
			}
		}
	}
}

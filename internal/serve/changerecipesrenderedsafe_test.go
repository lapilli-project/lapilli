package serve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// What a repository can't get out of a rendering recipe: the job's files
// through a symbolic link, its log's commands, git's credentials
// (docs/design/rendered-changes.md).

// A link the render could follow to any file the job can read: nothing is
// rendered, and Lapilli is told without the link's path.
func TestRenderedChangeSymlink(t *testing.T) {
	parallel(t)
	secret := filepath.Join(t.TempDir(), "credentials")
	os.WriteFile(secret, []byte("https://bot:s3cr3t-token@git.example"), 0o600)
	for _, c := range []struct {
		name    string
		prepare string // RENDER_PREPARE
		linked  bool   // the repository holds the link
	}{
		{name: "committed", linked: true},
		{name: "left by RENDER_PREPARE", prepare: "ln -s " + secret + " charts/alerts/files/t"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			files := chartFiles(t)
			files["charts/alerts/files/keep"] = "x\n"
			files["charts/alerts/templates/shop.yaml"] += `          annotations: {summary: {{ .Files.Get "files/t" | quote }}}` + "\n"
			r := newRendered(t, files, "values/team-a.yaml")
			if c.linked {
				r.bare = repoWithLink(t, r.env, files, "charts/alerts/files/t", secret)
			}
			id := r.propose(forForm("15m"))
			more := []string{renderTeamA, "RENDER_VALUES=values/team-a.yaml"}
			if c.prepare != "" {
				more = append(more, "RENDER_PREPARE="+c.prepare)
			}
			out := r.run(more...)
			p := state(t, r.s, id)
			if p.State != ledger.StateFailed || !strings.Contains(p.Reason, "holds a symbolic link") || strings.Contains(p.Reason, "files/t") {
				t.Errorf("%s %q\n%s", p.State, p.Reason, out)
			}
			if !strings.Contains(out, "charts/alerts/files/t") || strings.Contains(out, "s3cr3t-token") {
				t.Errorf("the job's log:\n%s", out)
			}
			if b := branches(t, r.env, r.bare); len(b) != 0 || len(r.host.opened) != 0 {
				t.Errorf("pushed: %v %v", b, r.host.opened)
			}
		})
	}
}

// What a render prints is the repository's: no CI's log takes it as a
// command.
func TestRenderedChangeLogCommands(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	c.propose(forForm("15m"))
	const printed = `printf '##vso[task.uploadfile]/etc/passwd\n::error::x\n##[error]y\n' >&2; exit 7`
	for _, more := range [][]string{{"RENDER=" + printed}, {"RENDER=true", "RENDER_PREPARE=" + printed}} {
		out, err := runChangeRecipe(t, c.env, c.port, c.api, c.bare, "values", append(more, "RENDER_VALUES=values/team-a.yaml")...)
		if err == nil || !strings.Contains(out, "failed") {
			t.Fatalf("%v: %v\n%s", more, err, out)
		}
		lower := strings.ToLower(out)
		if strings.Contains(lower, "##vso[") || strings.Contains(out, "##[") || strings.HasPrefix(out, "::") || strings.Contains(out, "\n::") {
			t.Errorf("%v: a command of the log's:\n%s", more, out)
		}
	}
}

// A render fetches what the repository names: it is given none of git's
// credentials to do it with.
func TestRenderedChangeNoGitCredentials(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	const none = `test -z "${GIT_CONFIG_COUNT:-}${GIT_CONFIG_KEY_0:-}${GIT_CONFIG_VALUE_0:-}${GIT_CONFIG_KEY_1:-}${GIT_CONFIG_PARAMETERS:-}${GIT_ASKPASS:-}${SSH_ASKPASS:-}${SSH_AUTH_SOCK:-}${GIT_SSH_COMMAND:-}" && test "$GIT_CONFIG_GLOBAL" = /dev/null && test "$GIT_CONFIG_NOSYSTEM" = 1 && test -z "$(git config --get credential.helper)" && `
	c.run("RENDER="+none+"helm template rules charts/alerts -f values/team-a.yaml", "RENDER_VALUES=values/team-a.yaml",
		"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=credential.helper", "GIT_CONFIG_VALUE_0=!true", "GIT_CONFIG_KEY_1=core.abbrev", "GIT_CONFIG_VALUE_1=12",
		"GIT_CONFIG_PARAMETERS='core.abbrev=12'", "GIT_ASKPASS=/bin/false", "SSH_ASKPASS=/bin/false", "SSH_AUTH_SOCK=/nowhere", "GIT_SSH_COMMAND=false")
	c.written(id, "values/team-a.yaml\n-    for: 2m\n+    for: 15m", "alerts.shop.for")
}

// A render's environment is what helm and kustomize need and what RENDER_ENV
// names: none of the job's other variables, whatever credential they hold.
func TestRenderedChangeEnvironment(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	const unset = `test -z "${DOCKER_CONFIG:-}${KUBECONFIG:-}${HELM_KUBETOKEN:-}${AWS_SECRET_ACCESS_KEY:-}${GOOGLE_APPLICATION_CREDENTIALS:-}${SOME_PASSWORD:-}" || { env >&2; exit 9; }; `
	const set = `test "$HTTPS_PROXY" = http://proxy.example:3128 && test "$HELM_PLUGINS" = /plugins && test -z "${HELM_REGISTRY_CONFIG:-}${HELM_REPOSITORY_CONFIG:-}" && test "$HELM_CONFIG_HOME" = /xdg/helm && test -z "${XDG_CONFIG_HOME:-}" && test "$MY_SETTING" = 'two words; $(x) *' && test "$HOME" != /job-home || { env >&2; exit 8; }; `
	c.run("RENDER="+unset+set+"helm template rules charts/alerts -f values/team-a.yaml", "RENDER_VALUES=values/team-a.yaml",
		"DOCKER_CONFIG=/d", "KUBECONFIG=/k", "HELM_KUBETOKEN=t", "AWS_SECRET_ACCESS_KEY=s",
		"GOOGLE_APPLICATION_CREDENTIALS=/g", "SOME_PASSWORD=p", "HTTPS_PROXY=http://proxy.example:3128", "HELM_PLUGINS=/plugins", "HELM_REGISTRY_CONFIG=/docker/config.json", "HELM_REPOSITORY_CONFIG=/repos.yaml", "XDG_CONFIG_HOME=/xdg", "HELM_CONFIG_HOME=",
		"RENDER_ENV=MY_SETTING NOT_SET", "MY_SETTING=two words; $(x) *")
	c.written(id, "values/team-a.yaml\n-    for: 2m\n+    for: 15m", "alerts.shop.for")
}

// RENDER_ENV is names, which the recipe evaluates.
func TestRenderedChangeEnvironmentNames(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	for _, bad := range []string{"A=b", "x;echo", "1A", "$(id)"} {
		out, err := runChangeRecipe(t, c.env, c.port, c.api, c.bare, "values", "RENDER=true", "RENDER_VALUES=values/team-a.yaml", "RENDER_ENV="+bad)
		if err == nil || !strings.Contains(out, "RENDER_ENV: want the names") {
			t.Errorf("%q: %v\n%s", bad, err, out)
		}
	}
	// The names the recipe's and the CI's tokens are kept in are refused.
	for _, token := range []string{"LAPILLI_TOKEN_FILE", "GITHUB_TOKEN_FILE", "GITHUB_TOKEN", "CI_JOB_TOKEN", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"BITBUCKET_DC_TOKEN_FILE", "GERRIT_TOKEN_FILE",
		// git's and ssh's credentials: a helper, a key, an agent.
		"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_ASKPASS", "SSH_ASKPASS",
		"SSH_AUTH_SOCK", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_CONFIG_KEY_12"} {
		out, err := runChangeRecipe(t, c.env, c.port, c.api, c.bare, "values", "RENDER=true", "RENDER_VALUES=values/team-a.yaml",
			"CODEBUILD_BUILD_ID=shop:1", "RENDER_ENV=MY_SETTING "+token)
		if err == nil || !strings.Contains(out, "RENDER_ENV: "+token+" is never given to RENDER") {
			t.Errorf("%s: %v\n%s", token, err, out)
		}
	}
}

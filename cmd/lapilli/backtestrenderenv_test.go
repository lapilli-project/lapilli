package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// RENDER and RENDER_PREPARE run what the pull request holds: of the job's
// environment they are given what Helm and Kustomize need and what
// RENDER_ENV names, not the job's registry and cloud credentials, and never
// the recipe's or the CI's tokens.
func TestBacktestRecipeRenderEnvironment(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := newPRRepo(t, map[string]string{"chart/out.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"chart/out.yaml": shopRules("2h")})
	seen := filepath.Join(t.TempDir(), "seen")
	const each = `"$DOCKER_CONFIG|$KUBECONFIG|$AWS_SECRET_ACCESS_KEY|$AWS_CONTAINER_CREDENTIALS_RELATIVE_URI|$CI_JOB_TOKEN|$CHART_LOGIN|$HTTPS_PROXY|${REPO:+repo}"`
	render := `printf '%s\n' ` + each + ` >>` + seen + `; cat chart/out.yaml`
	job := []string{"RENDER_PREPARE=" + render, "RENDER=" + render, "DOCKER_CONFIG=/job/docker", "KUBECONFIG=/job/kube",
		"AWS_SECRET_ACCESS_KEY=key", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI=/role", "CI_JOB_TOKEN=job",
		"CHART_LOGIN=a $(echo b) c", "HTTPS_PROXY=http://proxy.example.com"}
	for _, c := range []struct {
		env  []string
		want string
	}{
		{nil, "||||||http://proxy.example.com|repo"},
		// Named, a value as it is, never evaluated; a token stays out.
		{[]string{"RENDER_ENV=CHART_LOGIN AWS_CONTAINER_CREDENTIALS_RELATIVE_URI CI_JOB_TOKEN"}, "|||/role||a $(echo b) c|http://proxy.example.com|repo"},
		// On CodeBuild the container's credentials are the project's role.
		{[]string{"RENDER_ENV=KUBECONFIG AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "CODEBUILD_BUILD_ID=b:1"}, "|/job/kube|||||http://proxy.example.com|repo"},
	} {
		os.Remove(seen)
		rr := newRecipeRun(t, backtestHosts[0], repo)
		out, err := rr.run(append(append([]string{"FAIL_ON_ERROR=true"}, job...), c.env...), "--prometheus", prom.URL)
		b, _ := os.ReadFile(seen)
		// RENDER_PREPARE and RENDER, in each of the two commits.
		if want := strings.Repeat(c.want+"\n", 4); string(b) != want {
			t.Errorf("%v: %v, RENDER was given\n%s\nwant\n%s\n%s", c.env, err, b, want, out)
		}
	}
	// Helm's own directories, where XDG's variables put them, for what an
	// earlier "helm repo add" or "helm registry login" kept; not XDG's
	// directories, which hold other tools' credentials, and not a registry or
	// repository file the job keeps elsewhere, which may be Docker's, unless
	// RENDER_ENV names it. What the job names for helm's directories wins.
	helm := `printf '%s\n' "$HELM_CONFIG_HOME|$HELM_CACHE_HOME|$HELM_DATA_HOME|$HELM_REGISTRY_CONFIG|$HELM_REPOSITORY_CONFIG|$XDG_CONFIG_HOME$XDG_CACHE_HOME$XDG_DATA_HOME" >>` + seen + `; cat chart/out.yaml`
	for _, c := range []struct {
		env  []string
		want string
	}{
		{[]string{"XDG_CONFIG_HOME=/x/config", "XDG_CACHE_HOME=/x/cache", "XDG_DATA_HOME=/x/data", "HELM_REGISTRY_CONFIG=/r.json", "HELM_REPOSITORY_CONFIG=/repos.yaml",
			"HELM_CONFIG_HOME=", "HELM_CACHE_HOME=", "HELM_DATA_HOME="}, "/x/config/helm|/x/cache/helm|/x/data/helm|||"},
		{[]string{"XDG_CONFIG_HOME=/x/config", "HELM_CONFIG_HOME=/h", "HELM_CACHE_HOME=/c", "HELM_DATA_HOME=/d", "HELM_REGISTRY_CONFIG=", "HELM_REPOSITORY_CONFIG="}, "/h|/c|/d|||"},
		// A file shared on purpose, by naming it.
		{[]string{"XDG_CONFIG_HOME=/x/config", "HELM_CONFIG_HOME=/h", "HELM_CACHE_HOME=/c", "HELM_DATA_HOME=/d", "HELM_REGISTRY_CONFIG=/r.json", "HELM_REPOSITORY_CONFIG=/repos.yaml",
			"RENDER_ENV=HELM_REGISTRY_CONFIG HELM_REPOSITORY_CONFIG"}, "/h|/c|/d|/r.json|/repos.yaml|"},
	} {
		os.Remove(seen)
		rr := newRecipeRun(t, backtestHosts[0], repo)
		out, err := rr.run(append([]string{"FAIL_ON_ERROR=true", "RENDER=" + helm}, c.env...), "--prometheus", prom.URL)
		b, _ := os.ReadFile(seen)
		if want := strings.Repeat(c.want+"\n", 2); string(b) != want {
			t.Errorf("%v: %v, RENDER was given\n%s\nwant\n%s\n%s", c.env, err, b, want, out)
		}
	}
	rr := newRecipeRun(t, backtestHosts[0], repo)
	if out, err := rr.run([]string{"RENDER=true", "RENDER_ENV=A=b"}); err == nil || !strings.Contains(out, "RENDER_ENV: want the names") {
		t.Errorf("%v\n%s", err, out)
	}
}

// The changes recipe, the backtest's and the rules history's build a render's
// environment with the same code: each is copied and run by itself, so each
// holds it.
func TestRecipesShareTheRenderEnvironment(t *testing.T) {
	var blocks []string
	for _, p := range []string{"../../recipes/backtest/lib.sh", "../../recipes/changes/lib.sh", "../../recipes/versions/git.sh"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		_, from, ok := strings.Cut(string(b), "# >>> the render environment")
		block, _, ok2 := strings.Cut(from, "# <<< the render environment")
		if !ok || !ok2 {
			t.Fatalf("%s: no render environment block", p)
		}
		blocks = append(blocks, block)
	}
	for _, b := range blocks[1:] {
		if b != blocks[0] {
			t.Errorf("they differ:\n%s\n---\n%s", blocks[0], b)
		}
	}
}

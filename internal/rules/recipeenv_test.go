package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The rules history's RENDER runs what a repository holds: of the
// environment it is given what Helm and Kustomize need and what RENDER_ENV
// names, not the registry and cloud credentials the recipe runs with, and
// never the clone's token.
func TestVersionsRecipeRenderEnvironment(t *testing.T) {
	repo := recipeRepo(t)
	seen := filepath.Join(t.TempDir(), "seen")
	render := `printf '%s\n' "$DOCKER_CONFIG|$KUBECONFIG|$AWS_SECRET_ACCESS_KEY|$TOKEN_FILE|$GITHUB_TOKEN$ACTIONS_RUNTIME_TOKEN$GITHUB_TOKEN_FILE|$CHART_LOGIN|$HTTPS_PROXY|$GIT_CONFIG_NOSYSTEM|${REPO:+repo}" >>` + seen + `; cat alerts/a.yaml`
	job := []string{"REPO=" + repo, "PATHS=alerts/", "SINCE=2026-10-26", "RENDER=" + render,
		"DOCKER_CONFIG=/job/docker", "KUBECONFIG=/job/kube", "AWS_SECRET_ACCESS_KEY=key", "TOKEN_FILE=/job/token",
		"GITHUB_TOKEN=ghp", "ACTIONS_RUNTIME_TOKEN=rt", "GITHUB_TOKEN_FILE=/job/gh",
		"CHART_LOGIN=a $(echo b) c", "HTTPS_PROXY=http://proxy.example.com"}
	for _, c := range []struct{ named, want string }{
		{"", "||||||http://proxy.example.com|1|repo"},
		// Named, a value as it is, never evaluated; the clone's, the
		// recipes' and the CI's tokens stay out.
		{"RENDER_ENV=KUBECONFIG CHART_LOGIN TOKEN_FILE GITHUB_TOKEN ACTIONS_RUNTIME_TOKEN GITHUB_TOKEN_FILE", "|/job/kube||||a $(echo b) c|http://proxy.example.com|1|repo"},
	} {
		os.Remove(seen)
		said, err := runRecipe(t, append(append([]string{}, job...), c.named, "OUT="+filepath.Join(t.TempDir(), "out"))...)
		b, _ := os.ReadFile(seen)
		if first, _, _ := strings.Cut(string(b), "\n"); err != nil || first != c.want {
			t.Errorf("%q: %v, RENDER was given %q, want %q\n%s", c.named, err, first, c.want, said)
		}
	}
	if said, err := runRecipe(t, append(job, "RENDER_ENV=A=b", "OUT="+filepath.Join(t.TempDir(), "out"))...); err == nil || !strings.Contains(said, "RENDER_ENV: want the names") {
		t.Errorf("%v: %s", err, said)
	}
}

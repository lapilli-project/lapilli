package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The daily check of the Marketplace wrapper compares all of it with what the
// release's commit generates, not a line of it: a step added before the
// pinned one would run in every job that uses the action. And what the
// publishing script publishes is that commit's, not the working tree's.
func TestMarketplaceWrapperIsComparedWhole(t *testing.T) {
	read := func(p ...string) string {
		b, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, p...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	wf := read(".github", "workflows", "latest-release.yml")
	i := strings.Index(wf, "\n  marketplace:")
	if i < 0 {
		t.Fatal("no marketplace job")
	}
	job := wf[i:]
	for _, want := range []string{
		"ref: ${{ steps.find.outputs.commit }}",
		"persist-credentials: false",
		`go run ./recipes/backtest/marketplace "$TAG" "$COMMIT" < recipes/backtest/action.yml`,
		`cmp "$RUNNER_TEMP/action.yml" "$RUNNER_TEMP/there-action.yml"`,
	} {
		if !strings.Contains(job, want) {
			t.Errorf("the marketplace job lacks %q", want)
		}
	}
	if strings.Contains(job, "grep -Eq \"^ +- uses:") {
		t.Error("the marketplace job still checks one line of the wrapper")
	}
	pub := read("recipes", "backtest", "marketplace", "publish.sh")
	if !strings.Contains(pub, `git worktree add --quiet --detach "$work/src" "$commit"`) {
		t.Error("publish.sh doesn't generate from the commit of the tag")
	}
	for _, bad := range []string{"cp LICENSE ", "cp recipes/backtest/marketplace/", "go run ./recipes/backtest/marketplace \"$version\" \"$commit\" <\"$work/recipe.yml\""} {
		if strings.Contains(pub, bad) {
			t.Errorf("publish.sh publishes from the working tree: %q", bad)
		}
	}
}

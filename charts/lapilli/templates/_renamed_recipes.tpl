{{/* The recipes' variables renamed since 1.0's promise began, by their old
names: each is read by its recipe under the old name until the next major
release (docs/upgrading.md), so the chart passes a name as given and only
says, in NOTES.txt, which of the values hold one. Each entry has to (the new
name) and watchKey (the old name is also the key of a repository of
serve.backtest.watch.repositories, which the watch takes under both). */}}
{{- define "lapilli.renamedRecipeVariables" -}}
EXPECT_REQUIRED:
  to: FAIL_NO_EXPECTATION
  watchKey: true
EXPECT_FILE:
  to: EXPECT
{{- end -}}

{{/* recipeVariablesFound lists, as a JSON list of lines, each old recipe
variable a values file gives: in the env of a job (serve.jobsAPI.copy.jobs[],
serve.changes.pullRequests, serve.trackers, serve.backtest.watch) or as a key
of a repository the watch takes. */}}
{{- define "lapilli.recipeVariablesFound" -}}
{{- $v := .Values.AsMap -}}
{{- $old := include "lapilli.renamedRecipeVariables" . | fromYaml -}}
{{- $places := dict -}}
{{- range $i, $j := (dig "serve" "jobsAPI" "copy" "jobs" (list) $v) -}}
{{- if kindIs "map" $j -}}{{- $_ := set $places (printf "serve.jobsAPI.copy.jobs[%d].env" $i) (dig "env" (dict) $j) -}}{{- end -}}
{{- end -}}
{{- $_ := set $places "serve.changes.pullRequests.env" (dig "serve" "changes" "pullRequests" "env" (dict) $v) -}}
{{- $_ := set $places "serve.trackers.env" (dig "serve" "trackers" "env" (dict) $v) -}}
{{- $_ := set $places "serve.backtest.watch.env" (dig "serve" "backtest" "watch" "env" (dict) $v) -}}
{{- $found := list -}}
{{- range $path := keys $places | sortAlpha -}}
{{- $env := index $places $path -}}
{{- if kindIs "map" $env -}}
{{- range $name := keys $env | sortAlpha -}}
{{- if hasKey $old $name -}}{{- $found = append $found (printf "%s.%s is %s now" $path $name (index $old $name).to) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- range $i, $r := (dig "serve" "backtest" "watch" "repositories" (list) $v) -}}
{{- if kindIs "map" $r -}}
{{- range $name := keys $r | sortAlpha -}}
{{- if and (hasKey $old $name) (index $old $name).watchKey -}}{{- $found = append $found (printf "serve.backtest.watch.repositories[%d].%s is %s now" $i $name (index $old $name).to) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toJson $found -}}
{{- end -}}

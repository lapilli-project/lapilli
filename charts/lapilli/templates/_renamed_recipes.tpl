{{/* The recipes' variables renamed since 1.0's promise began, by their old
names: each is read by its recipe under the old name until the next major
release (docs/upgrading.md), so the chart passes a name as given and only
says, in NOTES.txt, which of the values hold one where a recipe reads it.
Each entry has to (the new name), env (the dotted paths of the env maps in
which the recipe that reads it is given it) and watchKey (the old name is
also the key of a repository of serve.backtest.watch.repositories, which the
watch takes under both). A name is flagged only where it is read: the watch
passes nothing of its env to the backtest, so its env is no place for
either. */}}
{{- define "lapilli.renamedRecipeVariables" -}}
EXPECT_REQUIRED:
  to: FAIL_NO_EXPECTATION
  watchKey: true
EXPECT_FILE:
  to: EXPECT
  env:
    - serve.changes.pullRequests.env
{{- end -}}

{{/* recipeVariablesFound lists, as a JSON list of lines, each old recipe
variable a values file gives where its recipe reads it. */}}
{{- define "lapilli.recipeVariablesFound" -}}
{{- $v := .Values.AsMap -}}
{{- $old := include "lapilli.renamedRecipeVariables" . | fromYaml -}}
{{- $found := list -}}
{{- range $name := keys $old | sortAlpha -}}
{{- $r := index $old $name -}}
{{- range $path := ($r.env | default list) -}}
{{- $env := $v -}}
{{- range $k := splitList "." $path -}}{{- if kindIs "map" $env -}}{{- $env = index $env $k -}}{{- end -}}{{- end -}}
{{- if and (kindIs "map" $env) (hasKey $env $name) -}}{{- $found = append $found (printf "%s.%s is %s now" $path $name $r.to) -}}{{- end -}}
{{- end -}}
{{- if $r.watchKey -}}
{{- range $i, $repo := (dig "serve" "backtest" "watch" "repositories" (list) $v) -}}
{{- if and (kindIs "map" $repo) (hasKey $repo $name) -}}{{- $found = append $found (printf "serve.backtest.watch.repositories[%d].%s is %s now" $i $name $r.to) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toJson $found -}}
{{- end -}}

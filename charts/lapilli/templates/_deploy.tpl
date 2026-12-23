{{/* What a cluster with rules of its own asks of the pods: imagePullSecrets,
proxy, extraEnv, podSecurityContext, priorityClassName and
topologySpreadConstraints. */}}

{{/* The proxy's variables, in both cases (curl reads http_proxy in lower
case alone), as items of a container's env list. root is the chart's own
context; env, a job's own env map, whose variables win. NO_PROXY has, beside
proxy.no, the clouds' metadata and credentials servers, on the node itself
(the SDKs would ask them through the proxy), and the names the chart's jobs
reach lapilli's Services by. */}}
{{- define "lapilli.proxyEnv" -}}
{{- $root := .root -}}
{{- $p := $root.Values.proxy | default dict -}}
{{- if or $p.http $p.https $p.no -}}
{{- $no := list -}}
{{- with $p.no }}{{ $no = append $no . }}{{ end -}}
{{- if ne (toString $p.no) "*" -}}
{{- $no = concat $no (list "169.254.169.254" "169.254.170.2" "169.254.170.23" "fd00:ec2::23" "metadata.google.internal") -}}
{{- end -}}
{{- if and (eq $root.Values.mode "serve") (ne (toString $p.no) "*") -}}
{{- $full := include "lapilli.fullname" $root -}}
{{- $no = append $no $full -}}
{{- if (((($root.Values.serve).backtest).watch).enabled) -}}
{{- $no = append $no (printf "%s-backtest.%s.svc" $full $root.Release.Namespace) -}}
{{- $no = append $no (printf "%s-backtest-wakes.%s.svc" $full $root.Release.Namespace) -}}
{{- end -}}
{{- end -}}
{{- $own := .env | default dict -}}
{{- $items := list -}}
{{- range $name, $v := dict "HTTP_PROXY" $p.http "HTTPS_PROXY" $p.https "NO_PROXY" (join "," $no) -}}
{{- if and $v (not (hasKey $own $name)) (not (hasKey $own (lower $name))) -}}
{{- range $n := list $name (lower $name) -}}
{{- $items = append $items (printf "- name: %s\n  value: %s" $n (quote $v)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- join "\n" $items -}}
{{- end -}}
{{- end -}}

{{/* What those values may be. A proxy's value is never repeated: it may hold
a password. */}}
{{- define "lapilli.deployChecks" -}}
{{- $v := .Values -}}
{{- with $v.imagePullSecrets -}}
{{- if not (kindIs "slice" .) }}{{ fail (printf "imagePullSecrets is a list of Secrets, such as [{name: registry}] (not %s %v)" (kindOf .) .) }}{{ end -}}
{{- range . -}}
{{- if not (and (kindIs "map" .) (kindIs "string" .name) .name (eq (len .) 1)) }}{{ fail (printf "imagePullSecrets: each entry is {name: SECRET} (not %s %v)" (kindOf .) .) }}{{ end -}}
{{- end -}}
{{- end -}}
{{- if not (kindIs "invalid" $v.proxy) -}}
{{- if not (kindIs "map" $v.proxy) }}{{ fail (printf "proxy is {http, https, no} (not a %s)" (kindOf $v.proxy)) }}{{ end -}}
{{- /* YAML, as Helm reads it, takes an unquoted no: for the key false. */ -}}
{{- if hasKey $v.proxy "false" -}}
{{- $no := index $v.proxy "false" -}}
{{- if and $v.proxy.no (ne (toString $v.proxy.no) (toString $no)) }}{{ fail "proxy.no is given twice, as no and as \"no\"" }}{{ end -}}
{{- $_ := set $v.proxy "no" $no -}}
{{- $_ := unset $v.proxy "false" -}}
{{- end -}}
{{- range $k, $x := $v.proxy -}}
{{- if not (has $k (list "http" "https" "no")) }}{{ fail (printf "proxy.%s: proxy has http, https and no" $k) }}{{ end -}}
{{- if not (or (kindIs "invalid" $x) (kindIs "string" $x)) }}{{ fail (printf "proxy.%s is a string (not a %s)" $k (kindOf $x)) }}{{ end -}}
{{- if and (ne $k "no") (contains "@" (toString $x)) }}{{ fail (printf "proxy.%s: a proxy URL with a user or password would sit in the pod's spec: leave it empty, and give %s_PROXY in extraEnv from a Secret" $k (upper $k)) }}{{ end -}}
{{- end -}}
{{- end -}}
{{- with $v.extraEnv -}}
{{- if not (kindIs "slice" .) }}{{ fail (printf "extraEnv is a list of variables, such as [{name: A, value: b}] (not %s %v)" (kindOf .) .) }}{{ end -}}
{{- $p := $v.proxy | default dict -}}
{{- $set := dict "GOMEMLIMIT" true -}}
{{- range $name, $on := dict "HTTP_PROXY" $p.http "HTTPS_PROXY" $p.https "NO_PROXY" (or $p.http $p.https $p.no) -}}
{{- if $on }}{{ $_ := set $set $name true }}{{ $_ := set $set (lower $name) true }}{{ end -}}
{{- end -}}
{{- $seen := dict -}}
{{- range . -}}
{{- if not (and (kindIs "map" .) (kindIs "string" .name) .name) }}{{ fail "extraEnv: each entry is a variable with a name, as in a container's env" }}{{ end -}}
{{- if hasKey $set .name }}{{ fail (printf "extraEnv: %s is set by the chart" .name) }}{{ end -}}
{{- if hasKey $seen .name }}{{ fail (printf "extraEnv: %s is given twice" .name) }}{{ end -}}
{{- $_ := set $seen .name true -}}
{{- end -}}
{{- end -}}
{{- if not (or (kindIs "invalid" $v.podSecurityContext) (kindIs "map" $v.podSecurityContext)) }}{{ fail (printf "podSecurityContext is a map, as a pod's securityContext (not a %s)" (kindOf $v.podSecurityContext)) }}{{ end -}}
{{- if not (or (kindIs "invalid" $v.priorityClassName) (kindIs "string" $v.priorityClassName)) }}{{ fail (printf "priorityClassName is a PriorityClass's name, a string (not %s %v)" (kindOf $v.priorityClassName) $v.priorityClassName) }}{{ end -}}
{{- with $v.topologySpreadConstraints -}}
{{- if not (kindIs "slice" .) }}{{ fail (printf "topologySpreadConstraints is a list of constraints, as a pod's (not %s %v)" (kindOf .) .) }}{{ end -}}
{{- range . }}{{ if not (kindIs "map" .) }}{{ fail (printf "topologySpreadConstraints: each entry is a constraint, a map (not %s %v)" (kindOf .) .) }}{{ end }}{{ end -}}
{{- end -}}
{{- end -}}

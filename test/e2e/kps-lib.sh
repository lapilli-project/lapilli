# shellcheck shell=bash disable=SC2034 # prom_values is the sourcing script's
# PROMETHEUS_IMAGE for kube-prometheus-stack (kubernetes-rules.sh,
# rollouts.sh): REGISTRY/REPOSITORY[:TAG][@DIGEST], as the chart's values
# take it, in the array prom_values, empty when PROMETHEUS_IMAGE is unset.
#
# The Prometheus resource is told the image's own version, as the image
# says it (prometheus --version). The chart would tell it the tag, and the
# operator makes no Prometheus for a version it can't read: a tag of
# latest, or none beside a digest, left the cluster without one.
prom_values=()
if [ -n "${PROMETHEUS_IMAGE:-}" ]; then
  if ! [[ $PROMETHEUS_IMAGE =~ ^[A-Za-z0-9][A-Za-z0-9._/:@-]*$ ]]; then
    echo "PROMETHEUS_IMAGE is not an image reference: '$PROMETHEUS_IMAGE'" >&2
    exit 2
  fi
  ref=$PROMETHEUS_IMAGE sha='' tag='' registry=docker.io
  case $ref in *@sha256:*) sha=${ref#*@} ref=${ref%%@*} ;; esac
  case ${ref##*/} in *:*) tag=${ref##*:} ref=${ref%:*} ;; esac
  repository=$ref
  case ${ref%%/*} in
    *.* | *:* | localhost) if [[ $ref == */* ]]; then registry=${ref%%/*} repository=${ref#*/}; fi ;;
  esac
  # "prometheus, version 3.16.0 (branch: HEAD, revision: ...)"
  prom_image_version=$(docker run --rm "$PROMETHEUS_IMAGE" --version | sed -n '1s/^prometheus, version \([0-9][0-9A-Za-z.+-]*\) .*/\1/p')
  if [ -z "$prom_image_version" ]; then
    echo "$PROMETHEUS_IMAGE didn't say its version (prometheus --version)" >&2
    exit 1
  fi
  prom_values=(--set-string "prometheus.prometheusSpec.image.registry=$registry"
    --set-string "prometheus.prometheusSpec.image.repository=$repository"
    --set-string "prometheus.prometheusSpec.image.tag=$tag" --set-string "prometheus.prometheusSpec.image.sha=$sha"
    --set-string "prometheus.prometheusSpec.version=v$prom_image_version")
  echo "PROMETHEUS_IMAGE=$PROMETHEUS_IMAGE, version $prom_image_version"
fi

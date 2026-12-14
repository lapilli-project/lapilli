# Public rule sets

The alert and recording rules people run, as their repositories publish
them, for checking that Lapilli reads and replays them as Prometheus does:
the monitoring mixins of Kubernetes, node-exporter, Prometheus,
Alertmanager, etcd and CoreDNS, Loki's and Mimir's, and
awesome-prometheus-alerts. `sources.txt` pins each file to a repository and
a commit, with its SHA-256; `files/` holds the copy. `./fetch.sh` takes them
again after a commit there is moved.

- `test/promqldiff`: every expression read by Lapilli's readers of PromQL
  and by Prometheus's parser, and compared.
- `internal/rules` (`TestRuleSetsRead`): every file read by the rule reader,
  and every group's and rule's fields kept.
- [`test/replaydiff`](../replaydiff/README.md): each alerting rule replayed
  over made-up series, and held to what `promtool test rules` fires over the
  same series. See [docs/check-replay.md](../../docs/check-replay.md).

## Whose they are

The files are their authors', kept unchanged.

| Set | From | License |
|---|---|---|
| `kubernetes`, `node-exporter`, `prometheus`, `alertmanager`, `etcd`, `coredns` | [monitoring-mixins/website](https://github.com/monitoring-mixins/website), the mixins rendered | [Apache-2.0](https://github.com/monitoring-mixins/website/blob/master/LICENSE) |
| `loki` | [grafana/loki](https://github.com/grafana/loki), `production/loki-mixin-compiled` | [Apache-2.0](https://github.com/grafana/loki/blob/main/LICENSING.md), as `production/` is |
| `mimir` | [grafana/mimir](https://github.com/grafana/mimir), `operations/mimir-mixin-compiled` | [Apache-2.0](https://github.com/grafana/mimir/blob/main/operations/LICENSE_APACHE2) |
| `awesome` | [samber/awesome-prometheus-alerts](https://github.com/samber/awesome-prometheus-alerts), `dist/rules` | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), by Samuel Berthe and contributors |

The Apache License 2.0 is the repository's [LICENSE](../../LICENSE).

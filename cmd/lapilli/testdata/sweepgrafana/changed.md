[//]: # (lapilli-compare {"nothing_changed":false,"changed":1,"added":0,"removed":0,"same":0,"alike":0,"unreplayed":0,"recording_changed":0,"recording_read":0,"recording_not_replayed":0,"firings_before":5,"firings_after":10,"incidents_given":true,"incidents":6,"incidents_changed":6,"no_record":false,"expected":false,"expectations_broken":0,"expectations_already_broken":0,"unexpected":0,"scenarios_unrun":0,"missed_checked":false,"incidents_missed":0,"missed_not_known":0,"missed_limited":0,"sweeps":{"swept":1,"better":1,"more":0}})
### Lapilli backtest, 2026-10-12 00:00 → 2026-11-02 00:00 UTC

Rules compared: **1 changed, 0 added, 0 taken away**, 0 the same.

| | Before | After |
|---|--:|--:|
| Firings | 5 | 10 |
| Incidents with no alert, of 6 | 2 | 0 |

#### Rules that differ

| Rule | Fired | ○ Caught | ● Nothing | Precision | Refired |
| --- | --: | --: | --: | --: | --: |
| `CheckoutGrafanaBusy` | 5 → 10 | 4 → 6 | 1 → 4 | 80% → 60% | 0 → 0 |

#### Incidents caught differently

| Incident | Start | Before | After |
| --- | --- | --- | --- |
| `INC-20` `Checkout slow` | 2026-10-13 01:00 | `CheckoutGrafanaBusy` +5m | `CheckoutGrafanaBusy` +10m |
| `INC-19` `Checkout slow` | 2026-10-14 01:00 | `CheckoutGrafanaBusy` +5m | `CheckoutGrafanaBusy` +10m |
| `INC-18` `Checkout slow` | 2026-10-15 01:00 | ✗ nothing fired | `CheckoutGrafanaBusy` +10m |
| `INC-17` `Checkout slow` | 2026-10-16 01:00 | ✗ nothing fired | `CheckoutGrafanaBusy` +10m |
| `INC-16` `Checkout slow` | 2026-10-17 01:00 | `CheckoutGrafanaBusy` +5m | `CheckoutGrafanaBusy` +10m |
| `INC-4` `Checkout slow` | 2026-10-29 01:00 | `CheckoutGrafanaBusy` +5m | `CheckoutGrafanaBusy` +10m |

#### Around the changed rules

<details><summary>Around a changed rule (23 rows)</summary>

Around `CheckoutGrafanaBusy`'s change

The grid is a cross, not every pair: the rule's own "for" with each number, the others held, and its own numbers with each "for".

1. `$B > 0.8` as it is: 8 others, from 0.64 to 0.96
2. `$B < 0.97` as it is: 8 others, from 0.81 to 1.16

Held: `$B < 0.97`, numbers past the range's other end aren't tried.

Each pair is a replay of its own: 23 replays. The whole grid, every number with every "for", is 103 replays.

| Number | For | Firings | Black | No record | Caught | Delay | Last 7: black | Caught | Vs the change |  |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `$B > 0.84` | 10m | 5 | 0 | 0 | 5 of 5 | +10m | 1 | 1 of 1 | holds | ← better, holds |
| – | none | 7 | 2 | 0 | 5 of 5 | +0s | 2 | 1 of 1 | same |  |
| – | 10m | 7 | 2 | 0 | 5 of 5 | +10m | 2 | 1 of 1 | same | ← the change |
| `$B > 0.9, $B < 0.99` | 5m | 3 | 0 | 0 | 3 of 5 | +5m | 1 | 1 of 1 | holds | ← before the change |

A row better than the change on the days chosen on that holds on the last 7: `$B > 0.84 for 10m`.

</details>

1 rule swept around its change; it picks nothing: a row better than the change that holds is one to try in a pull request.


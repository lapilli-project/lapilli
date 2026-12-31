---
layout: default
home: true
lang: es
permalink: /es/
title: ¿Cuáles de tus alertas merecen avisar a alguien?
description: "Lapilli juzga cada disparo frente a lo que de verdad salió mal: una piedra blanca cuando detectó un incidente, una negra cuando no pasaba nada. Una vez con lapilli verdict, o cada hora con lapilli serve."
---

<section class="sec hero" markdown="1">

<p class="tags"><span class="tag">Apache-2.0 · código abierto</span>{% if site.version %}
<a href="{{ site.repo }}/releases/tag/{{ site.version }}">Ya está disponible Lapilli {{ site.version }}: novedades</a>{% endif %}</p>

# ¿Cuáles de tus alertas merecen avisar a alguien?

<div class="strip" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

<p class="lede">Lapilli juzga cada disparo frente a lo que de verdad salió mal: una piedra blanca si detectó un incidente, una negra si no pasaba nada.</p>

<div class="cta">
  <a class="primary" href="{{ '/docs/getting-started/' | relative_url }}">Empezar <span aria-hidden="true">→</span></a>
  <a href="{{ '/docs/' | relative_url }}">Leer la documentación</a>
  <a href="#help-build-it">Ayuda a construirlo</a>
</div>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```

<p class="hint"><code>lapilli demo</code> juzga una semana inventada de alertas. O <a href="#install">un binario, la imagen o el chart</a>.</p>

<div class="shot">
<div class="chrome" aria-hidden="true"><i></i><i></i><i></i></div>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-dashboard-dark.png' | relative_url }}">
  <img alt="El resumen general de lapilli serve, con sus páginas en una barra lateral: la semana como título; una banda con cinco estados: 1 incidente sin detectar, el más grande y en rojo, con su nombre, precisión, reglas ruidosas y notificaciones en vano mientras se dormía en ámbar, el backtest en verde; y qué arreglar primero, una fila por regla con los disparos de la semana dibujados de lunes a domingo sobre los incidentes y las horas de sueño: una regla cuyo for más largo baja sus disparos de 41 a 9 en el backtest y sigue detectando los 2 incidentes que detectó, con un botón para proponerlo" src="{{ '/serve-dashboard.png' | relative_url }}" width="1240" height="980">
</picture>
</div>

</section>

<section class="sec proof" id="proof" markdown="1">

<ul class="facts">
  <li>{% include icons/chart-line.svg %}<b>Lee</b> APIs compatibles con Prometheus, Grafana, Loki, alarmas de una nube</li>
  <li>{% include icons/terminal.svg %}<b>Se ejecuta</b> <code>lapilli verdict</code> una vez, <code>lapilli serve</code> cada hora</li>
  <li>{% include icons/hard-drive.svg %}<b>Guarda</b> un archivo SQLite, o Postgres compartido</li>
  <li>{% include icons/user-check.svg %}<b>Cambia</b> solo lo que aprueba una persona</li>
</ul>

<div class="nums"><p class="label">Probado con un Grafana de producción</p>
<div class="pair"><p class="num"><b>71</b> <span>reglas de alerta, todas reproducidas</span></p>
<p class="num"><b>177</b> <span>disparos de su regla más ruidosa, como los contó a mano su equipo</span></p></div></div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/circle-question-mark.svg %}Tres preguntas</p>

## La alerta saltó. ¿Y después? {#the-alert-fired-then-what}

Una alerta dice que se cruzó un umbral, no si avisar a alguien fue lo correcto.

<div class="grid q">
  <div><i class="stone b" aria-hidden="true"></i><h3>¿Pasaba algo de verdad?</h3><p>Lapilli cuenta los disparos de cada regla: con incidente, o sin nada.</p></div>
  <div><i class="stone w" aria-hidden="true"></i><h3>¿Lo detectó alguna alerta?</h3><p>Muestra los incidentes que ninguna regla detectó y las reglas que casi lo hicieron.</p></div>
  <div><i class="stone h" aria-hidden="true"></i><h3>¿Qué hará este cambio?</h3><p>Hace un backtest de un <code>for</code> más largo o un umbral nuevo sobre semanas pasadas, antes de fusionar.</p></div>
</div>

</section>

<section class="sec hinge" markdown="1">

<p class="kicker">{% include icons/terminal.svg %}El informe</p>

## Una vez: `lapilli verdict` {#once-lapilli-verdict}

Haz un backtest de una semana, un mes o un cambio, y obtén este informe.

<figure class="report">
<div class="titlebar">lapilli verdict</div>
<pre><code><span class="ln" style="--i:0">$ lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
</span><span class="ln" style="--i:1">    --incidents incidents.yaml --impact 'sum(rate(http_5xx[5m])) / sum(rate(http_total[5m])) &gt; 0.01'
</span><span class="ln" style="--i:2">Lapilli  2026-10-26 00:00 → 2026-11-02 00:00 Asia/Seoul (+09:00)
</span><span class="ln" style="--i:3">148 firings, 3 incidents written down, 1 more found by --impact
</span><span class="ln" style="--i:4">
</span><span class="ln" style="--i:5">RULE                SEVERITY  FIRED  <span class="st w">○</span> CAUGHT  <span class="st b">●</span> NOTHING  PRECISION  REFIRED
</span><span class="ln" style="--i:6"><span class="hot">ExportJob5xx        critical  118    0         118        0%         41</span></span><span class="ln" style="--i:7">CheckoutLatencyP99  warning   14     2         12         14%        3
</span><span class="ln" style="--i:8">ReadReplicaLag      warning   9      1         8          11%        0
</span><span class="ln" style="--i:9">NodeNotReady        critical  4      0         4          0%         0
</span><span class="ln" style="--i:10">DBPrimaryCPU        critical  3      2         1          67%        0</span></code></pre>
<details class="whole"><summary>El informe completo</summary>
<pre><code>Noisy rules that a longer "for" would quiet, still catching every incident they caught:
RULE                FOR       FIRED     INCIDENTS  CAUGHT LATER BY
ExportJob5xx        5m → 15m  118 → 31  0          –
CheckoutLatencyP99  5m → 10m  14 → 6    1          up to 4m

Out of hours, in Asia/Seoul (at work mon-fri 08:00-18:00, asleep 22:00-08:00):
of the firings that caught nothing, 57 came while people slept, and 37 more off hours.
RULE                SEVERITY  <span class="st b">●</span> ASLEEP  <span class="st b">●</span> OFF HOURS  <span class="st b">●</span> AT WORK
ExportJob5xx        critical  52        31           35
NodeNotReady        critical  3         0            1
ReadReplicaLag      warning   2         1            5
CheckoutLatencyP99  warning   0         4            8
DBPrimaryCPU        critical  0         1            0

What each rule adds: the incidents it caught, those it caught before any other rule, those no other rule caught:
RULE                INCIDENTS  FIRST  ALONE
CheckoutLatencyP99  1          0      0
DBPrimaryCPU        1          1      1
ReadReplicaLag      1          1      1
A noisy rule's catch doesn't count beside one by a rule that isn't noisy.

38 rules never fired: CertificateExpiring, DiskWillFillIn4h, EtcdNoLeader, KafkaUnderReplicated, NodeClockSkew, PodCrashLooping, PVCAlmostFull, RedisDown, TargetDown, WatchdogMissing and 28 more, all in --json.

INCIDENT                         START             LASTED  CAUGHT BY
INC-41 Checkout errors           2026-10-28 12:01  38m     DBPrimaryCPU +2m, CheckoutLatencyP99 +6m (noisy)
INC-42 Search timeouts           2026-10-30 09:15  1h12m   ReadReplicaLag -3m
INC-43 Batch stuck               2026-10-31 02:40  –       ✗ nothing fired
impact-1 user impact (--impact)  2026-11-01 21:27  24m     ✗ nothing fired

✗ 2 of 4 incidents had no alert.
! --impact-for 5m counts impact that lasted 5m as an incident, but 9 of the 43 rules judged fire only once
  their condition held longer: their "for" and one evaluation, with no "for" an evaluation (6m for 6
  of them). Impact shorter than that they can't be sure to catch. --impact-for 6m counts only what they can.

Rules that nearly caught them: their condition held, but not for their "for", or fired too late; or their value came within a fifth of their threshold.
INCIDENT  RULE             HELD          CHANGE         WOULD FIRE  FIRED  <span class="st b">●</span> NOTHING
INC-43    BatchQueueDepth  20m from -5m  for 30m → 19m  +14m        0 → 3  0 → 2
impact-1  CheckoutLatency  reached 0.86  &gt; 0.9 → 0.85   +6m         0 → 2  0 → 1</code></pre>
</details>
<figcaption>Una semana de alertas de una tienda pequeña. <code>lapilli demo</code> genera un informe como este en tu propia máquina.</figcaption>
</figure>

<div class="trio">
  <div>{% include icons/git-compare.svg %}<h3><code>--compare</code> y <code>--expect</code></h3><p>Reglas propuestas junto a las vigentes, ajustadas a lo esperado.</p><p class="go"><a href="{{ '/docs/compare/' | relative_url }}">Comparar (en inglés)</a></p></div>
  <div>{% include icons/rewind.svg %}<h3><code>--check-replay</code></h3><p>Contrasta el backtest con lo que se disparó.</p><p class="go"><a href="{{ '/docs/check-replay/' | relative_url }}">Comprobar el backtest (en inglés)</a></p></div>
  <div>{% include icons/eye-off.svg %}<h3><code>--check-content</code> y <code>--redact</code></h3><p>Revisa lo que dicen las alertas; alias para informes externos.</p><p class="go"><a href="{{ '/docs/check-content/' | relative_url }}">Revisar contenido (en inglés)</a> · <a href="{{ '/docs/redact/' | relative_url }}">Ocultar nombres (en inglés)</a></p></div>
</div>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/database.svg %}El historial</p>

## Cada hora: `lapilli serve` {#every-hour-lapilli-serve}

Un registro de cada disparo, incidente y versión de reglas, con backtest cada hora.

<div class="tour">
<ol class="steps">
<li class="step"><h3>Encuentra las reglas que más cuestan</h3><p>Reglas ruidosas y el <code>for</code> que las calmaría.</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">Lista de reglas (en inglés)</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="La lista de reglas de lapilli serve, filtrada a las reglas ruidosas de cuatro semanas: cada regla con sus insignias, sus dos últimas semanas por días, sus disparos, su precisión y qué hacer ahora" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure></li>
<li class="step"><h3>Lee una regla, semana a semana</h3><p>Cifras junto a semanas anteriores, 84 días en celdas.</p><p class="go"><a href="{{ '/docs/serve/#rules-and-proposals' | relative_url }}">La página de una regla (en inglés)</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="La página de una regla ruidosa en lapilli serve: sus insignias, qué hacer primero con su semana dibujada de lunes a domingo y un botón para proponerlo, sus cifras y los incidentes que detectó" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure></li>
<li class="step"><h3>Aprueba un cambio con su backtest</h3><p>Una persona lo aprueba, mostrado con su backtest.</p><p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">Cambiar reglas (en inglés)</a></p>
<figure class="here"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="Una propuesta en lapilli serve: el cambio de un for de 5m a 15m y su backtest, ahora y según lo propuesto, con los disparos de 343 a 226" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure></li>
</ol>
<div class="stage">
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rules-dark.png' | relative_url }}"><img alt="La lista de reglas de lapilli serve, filtrada a las reglas ruidosas de cuatro semanas: cada regla con sus insignias, sus dos últimas semanas por días, sus disparos, su precisión y qué hacer ahora" src="{{ '/serve-rules.png' | relative_url }}" width="1240" height="1600" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-rule-dark.png' | relative_url }}"><img alt="La página de una regla ruidosa en lapilli serve: sus insignias, qué hacer primero con su semana dibujada de lunes a domingo y un botón para proponerlo, sus cifras y los incidentes que detectó" src="{{ '/serve-rule.png' | relative_url }}" width="1240" height="980" loading="lazy"></picture></figure>
<figure class="frame"><picture><source media="(prefers-color-scheme: dark)" srcset="{{ '/serve-proposal-dark.png' | relative_url }}"><img alt="Una propuesta en lapilli serve: el cambio de un for de 5m a 15m y su backtest, ahora y según lo propuesto, con los disparos de 343 a 226" src="{{ '/serve-proposal.png' | relative_url }}" width="624" height="795" loading="lazy"></picture></figure>
</div>
</div>

<div class="groups">
  <div class="group see"><h3>Ver</h3>
  <ul>
    <li>{% include icons/layout-dashboard.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">El tablero</a></strong> <span>Qué corregir, según la semana</span></p></li>
    <li>{% include icons/file-clock.svg %}<p><strong><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">Backtest de cada cambio</a></strong> <span>Cada versión, sobre la semana anterior</span></p></li>
    <li>{% include icons/calendar-range.svg %}<p><strong><a href="{{ '/docs/serve/#marked-windows' | relative_url }}">Ventanas marcadas</a></strong> <span>Ventas y lanzamientos</span></p></li>
    <li>{% include icons/target.svg %}<p><strong><a href="{{ '/docs/serve-teams/#whether-lapilli-earns-its-keep' | relative_url }}">Resultados</a></strong> <span>Previsto y medido</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">La UI web (en inglés)</a></p></div>
  <div class="group record"><h3>Registrar</h3>
  <ul>
    <li>{% include icons/file-pen-line.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">Incidentes registrados</a></strong> <span>Añade uno; todo se rejuzga</span></p></li>
    <li>{% include icons/inbox.svg %}<p><strong><a href="{{ '/docs/incidents/' | relative_url }}">Incidentes de herramientas</a></strong> <span>PagerDuty, Jira, GitHub</span></p></li>
    <li>{% include icons/cloud.svg %}<p><strong><a href="{{ '/docs/cloud-alarms/' | relative_url }}">Alarmas de nube, guardadas</a></strong> <span>Más tiempo</span></p></li>
    <li>{% include icons/bell-ring.svg %}<p><strong><a href="{{ '/docs/notifications/' | relative_url }}">Notificaciones, no solo disparos</a></strong> <span>Con repeticiones</span></p></li>
    <li>{% include icons/activity.svg %}<p><strong><a href="{{ '/docs/impact/' | relative_url }}">Señales de impacto</a></strong> <span>Las ventanas son incidentes</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">Incidentes (en inglés)</a></p></div>
  <div class="group act"><h3>Actuar</h3>
  <ul>
    <li>{% include icons/moon.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">Ventanas de mantenimiento</a></strong> <span>Despliegues y lotes excusados</span></p></li>
    <li>{% include icons/flag.svg %}<p><strong><a href="{{ '/docs/serve/#measures-and-goals' | relative_url }}">Objetivos</a></strong> <span>Límites por equipo</span></p></li>
    <li>{% include icons/users.svg %}<p><strong><a href="{{ '/docs/serve-teams/#teams-quiet-windows-and-tasks' | relative_url }}">Equipos, tareas, comentarios</a></strong> <span>Plazos, enlaces al tracker</span></p></li>
    <li>{% include icons/send.svg %}<p><strong><a href="{{ '/docs/serve-teams/#notices-to-a-webhook-and-slack' | relative_url }}">Avisos y resúmenes</a></strong> <span>Webhook, Slack, semanal</span></p></li>
    <li>{% include icons/git-pull-request.svg %}<p><strong><a href="{{ '/docs/changing-rules/' | relative_url }}">Cambios con aprobación</a></strong> <span>Con backtest, como pull requests</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/changing-rules/' | relative_url }}">Cambiar reglas (en inglés)</a></p></div>
  <div class="group run"><h3>Operar</h3>
  <ul>
    <li>{% include icons/file-code.svg %}<p><strong><a href="{{ '/docs/serve/#the-web-ui' | relative_url }}">Declarado en Git</a></strong> <span>Un archivo, sin reinicio</span></p></li>
    <li>{% include icons/key-round.svg %}<p><strong><a href="{{ '/docs/serve-running/#who-may-change-what' | relative_url }}">Roles</a></strong> <span>Lector, editor, admin</span></p></li>
    <li>{% include icons/bot.svg %}<p><strong><a href="{{ '/docs/mcp/' | relative_url }}">Agentes por MCP</a></strong> <span>Proponen, nunca aprueban</span></p></li>
    <li>{% include icons/languages.svg %}<p><strong><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">Cuatro idiomas</a></strong> <span>Inglés, español, japonés, coreano</span></p></li>
    <li>{% include icons/siren.svg %}<p><strong><a href="{{ '/docs/metrics/#alerts-on-lapilli-itself' | relative_url }}">Alertas sobre Lapilli</a></strong> <span>Incluidas en el chart</span></p></li>
  </ul>
  <p class="go"><a href="{{ '/docs/serve-running/#signing-people-in' | relative_url }}">Inicio de sesión (en inglés)</a></p></div>
</div>

<ul class="pills">
  <li><a href="{{ '/docs/serve-running/#what-the-ledger-keeps' | relative_url }}">{% include icons/database.svg %}Un archivo SQLite o Postgres compartido</a></li>
  <li><a href="{{ '/docs/metrics/' | relative_url }}">{% include icons/chart-line.svg %}/metrics, dashboard de Grafana</a></li>
  <li><a href="{{ '/docs/serve/#accessibility-and-languages' | relative_url }}">{% include icons/shield-check.svg %}Sin scripts en la UI</a></li>
</ul>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/scale.svg %}Cuatro definiciones</p>

## Cómo juzga {#how-it-judges}

<figure class="judge">
{% include judge.svg %}
<ul class="legend">
  <li><i class="sw" aria-hidden="true"></i>Banda sombreada: un incidente</li>
  <li><i class="stone w" aria-hidden="true"></i>Blanca: lo detectó</li>
  <li><i class="stone b" aria-hidden="true"></i>Negra: no pasaba nada</li>
  <li><i class="stone r" aria-hidden="true"></i>Anillo: ya se disparaba</li>
</ul>
<figcaption>Un disparo detecta un incidente si empieza poco antes o durante él.</figcaption>
</figure>

<ul class="lines two">
  <li>{% include icons/bell-ring.svg %}<p><b>Los disparos</b> salen de hacer backtest de tus reglas contra el historial, o de registros copiados.</p></li>
  <li>{% include icons/siren.svg %}<p><b>Los incidentes</b> vienen de un archivo, la UI, la API, una herramienta de incidentes o señales de impacto.</p></li>
  <li>{% include icons/target.svg %}<p><b>Detectado:</b> empieza poco antes o durante el incidente, con etiquetas que coinciden.</p></li>
  <li>{% include icons/circle-question-mark.svg %}<p><b>Sin registro, no hay veredicto.</b> Un disparo que no detectó nada y sin registro cerca solo se cuenta.</p></li>
</ul>

<p class="go more"><a href="{{ '/docs/how-it-judges/' | relative_url }}">Cómo juzga, completo (en inglés)</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/cloud.svg %}Compatible con</p>

## Funciona donde están tus alertas {#works-where-your-alerts-are}

Cualquier API compatible con Prometheus, Loki para logs, y alarmas propias de una nube.

<div class="rows">
<ul class="chips"><li>Prometheus</li><li>Thanos</li><li>Mimir</li><li>VictoriaMetrics</li><li>Loki</li><li>Grafana</li></ul>
<ul class="chips"><li>CloudWatch</li><li>Azure Monitor</li><li>Cloud Monitoring</li><li>OCI Monitoring</li><li>Datadog</li><li>New Relic</li></ul>
</div>

<p class="go more"><a href="{{ '/docs/verdict/#any-prometheus-compatible-api' | relative_url }}">APIs compatibles con Prometheus (en inglés)</a> · <a href="{{ '/docs/loki/' | relative_url }}">Reglas sobre logs (en inglés)</a> · <a href="{{ '/docs/cloud-alarms/' | relative_url }}">Alarmas de nube (en inglés)</a></p>

</section>

<section class="sec band" markdown="1">

<p class="kicker">{% include icons/git-merge.svg %}Tu entorno</p>

## Empieza con lo que ya tienes {#start-from-what-you-have}

Nada se mueve antes: scripts de <a href="{{ site.repo }}/tree/main/recipes">recipes</a>, o flags.

<div class="grid tiles">
  <div>{% include icons/git-pull-request.svg %}<h3>Reglas en un repositorio</h3><p>Los pull requests que cambian reglas reciben un comentario de backtest.</p><p class="go"><a href="{{ '/docs/pr-backtests/' | relative_url }}">Backtests (en inglés)</a> · <a href="{{ site.repo }}/tree/main/recipes/backtest"><code>recipes/backtest</code></a></p></div>
  <div>{% include icons/siren.svg %}<h3>Incidentes en una herramienta</h3><p>Copiados desde PagerDuty, Jira, GitHub y más.</p><p class="go"><a href="{{ '/docs/incidents/' | relative_url }}">Incidentes (en inglés)</a> · <a href="{{ site.repo }}/tree/main/recipes/incidents"><code>recipes/incidents</code></a></p></div>
  <div>{% include icons/cloud.svg %}<h3>Historial de alarmas de una nube</h3><p>CloudWatch, Azure Monitor, Cloud Monitoring, OCI, Datadog, New Relic.</p><p class="go"><a href="{{ '/docs/cloud-alarms/' | relative_url }}">Alarmas de nube (en inglés)</a> · <a href="{{ site.repo }}/tree/main/recipes/firings"><code>recipes/firings</code></a></p></div>
  <div>{% include icons/file-clock.svg %}<h3>Las reglas como eran</h3><p>Desde git, Argo CD o Flux.</p><p class="go"><a href="{{ '/docs/how-it-judges/#rules-that-changed' | relative_url }}">Versiones (en inglés)</a> · <a href="{{ site.repo }}/tree/main/recipes/versions"><code>recipes/versions</code></a></p></div>
  <div>{% include icons/git-merge.svg %}<h3>Cambios como pull requests</h3><p>Los cambios aprobados se abren donde vive la regla.</p><p class="go"><a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">Cambiar reglas (en inglés)</a> · <a href="{{ site.repo }}/tree/main/recipes/changes"><code>recipes/changes</code></a></p></div>
  <div>{% include icons/list-checks.svg %}<h3>Tareas en tu tracker</h3><p>Jira, Linear, GitHub, GitLab y más.</p><p class="go"><a href="{{ '/docs/serve-connecting/#tasks-kept-in-step-with-a-tracker' | relative_url }}">Trackers (en inglés)</a> · <a href="{{ site.repo }}/tree/main/recipes/trackers"><code>recipes/trackers</code></a></p></div>
</div>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/shield-check.svg %}Confianza</p>

## Hecho para que puedas fiarte {#built-to-be-trusted}

<ul class="lines two">
  <li>{% include icons/user-check.svg %}<p><b>Aprobación primero.</b> Solo cambia lo que aprueba una persona; por defecto solo lee. <a href="{{ '/docs/changing-rules/#carrying-out-a-change' | relative_url }}">Cambiar reglas (en inglés)</a></p></li>
  <li>{% include icons/lock-keyhole.svg %}<p><b>Los secretos se quedan.</b> Se leen de archivos y nunca se muestran. <a href="{{ '/docs/faq/#does-it-send-data-anywhere' | relative_url }}">La FAQ (en inglés)</a></p></li>
  <li>{% include icons/badge-check.svg %}<p><b>Versiones comprobadas.</b> govulncheck, inmutables, procedencia verificable. <a href="https://github.com/lapilli-project/lapilli/blob/main/SECURITY.md#checking-a-release">Comprobar una versión (en inglés)</a></p></li>
  <li>{% include icons/eye.svg %}<p><b>A la vista de todos.</b> Avisos de seguridad privados, CodeQL, OpenSSF Scorecard.</p></li>
  <li>{% include icons/circle-person-arms-spread.svg %}<p><b>Para quien está de guardia.</b> WCAG 2.2 AA es un objetivo, vigilado en CI. <a href="https://github.com/lapilli-project/lapilli/blob/main/ACCESSIBILITY.md">Accesibilidad (en inglés)</a></p></li>
</ul>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/users.svg %}Participa</p>

## Ayuda a construirlo {#help-build-it}

Lapilli tiene un mantenedor y busca más, de más de una organización. Hay áreas abiertas que necesitan una cuenta de AWS o Azure, Loki o una herramienta de incidentes.

<ul class="cards">
  <li>{% include icons/map.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/ROADMAP.md">Hoja de ruta</a><span>lo que aún no hace</span></li>
  <li>{% include icons/sprout.svg %}<a href="https://github.com/lapilli-project/lapilli/labels/good%20first%20issue">Primeras issues</a><span>cambios pequeños; <a class="second" href="https://github.com/lapilli-project/lapilli/labels/help%20wanted">se busca ayuda</a></span></li>
  <li>{% include icons/users.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/MAINTAINERS.md">Mantenedores</a><span>de contribuir a mantener</span></li>
  <li>{% include icons/scale.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/GOVERNANCE.md">Gobernanza</a><span>principios y decisiones</span></li>
  <li>{% include icons/code.svg %}<a href="https://github.com/lapilli-project/lapilli/blob/main/CONTRIBUTING.md">Cómo contribuir</a><span>compilar, probar, enviar un cambio</span></li>
  <li>{% include icons/messages-square.svg %}<a href="https://github.com/lapilli-project/lapilli/discussions">Discusiones</a><span>preguntas, ideas, tus alertas</span></li>
</ul>

<p class="callout">El reporte más útil que hay: una regla cuyo backtest difiere de cómo se disparó realmente.</p>

</section>

<section class="sec" markdown="1">

<p class="kicker">{% include icons/download.svg %}Pruébalo</p>

## Instalar {#install}

<div class="ways">
<div markdown="1">
<h3>{% include icons/terminal.svg %}Go</h3>

```sh
go install lapilli.dev/cmd/lapilli@latest
lapilli demo
```
</div>
<div markdown="1">
<h3>{% include icons/download.svg %}Un binario</h3>

Linux y macOS, desde las [versiones]({{ site.repo }}/releases{% if site.version %}/tag/{{ site.version }}{% endif %}):

```sh
os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
{% if site.version %}curl -fsSL {{ site.repo }}/releases/download/{{ site.version }}/lapilli-{{ site.version }}-$os-$arch.tar.gz | tar -xz
./lapilli-{{ site.version }}-$os-$arch/lapilli demo{% else %}gh release download -R lapilli-project/lapilli -p "lapilli-*-$os-$arch.tar.gz"{% endif %}
```
</div>
<div markdown="1">
<h3>{% include icons/container.svg %}La imagen</h3>

```sh
docker run --rm ghcr.io/lapilli-project/lapilli{% if site.version %}:{{ site.version }}{% endif %} demo
```
</div>
<div markdown="1">
<h3>{% include icons/ship-wheel.svg %}El chart de Helm</h3>

CronJob semanal, o `mode=serve` cada hora:

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
```
</div>
</div>

Las versiones se comprueban antes de publicarse ([Comprobar una versión (en inglés)]({{ site.repo }}/blob/main/SECURITY.md#checking-a-release)). [Primeros pasos]({{ '/docs/getting-started/' | relative_url }}) lleva a un primer informe.

</section>

<section class="sec close" markdown="1">

<p class="kicker">Por qué piedras</p>

## El nombre {#the-name}

<div class="amph">{% include icons/amphora.svg %}</div>

<div class="ovid" markdown="1">

> *mos erat antiquus niveis atrisque lapillis,*<br>
> *his damnare reos, illis absolvere culpa*
>
> Era costumbre antigua juzgar con guijarros blancos y negros: los negros para
> condenar a los acusados, los blancos para absolverlos.
>
> — Ovidio, *Metamorfosis* XV.41–42

Los *lapilli* son piedras pequeñas. Cada disparo es un voto; una vez por semana se
vacía la urna y se cuentan las piedras.

</div>

<div class="strip again" aria-hidden="true"><span class="stone b" style="--i:0"></span><span class="stone b" style="--i:1"></span><span class="stone b" style="--i:2"></span><span class="stone w" style="--i:3"></span><span class="stone b" style="--i:4"></span><span class="stone b" style="--i:5"></span><span class="stone b" style="--i:6"></span><span class="stone b" style="--i:7"></span><span class="stone b" style="--i:8"></span><span class="stone w" style="--i:9"></span><span class="stone b" style="--i:10"></span><span class="stone b" style="--i:11"></span></div>

</section>

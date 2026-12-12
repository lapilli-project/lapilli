# promqldiff

Lapilli reads PromQL with readers of its own, so that the main module needs no
Prometheus. This module compares what they read with what Prometheus's parser
reads, over the PromQL in the repository and over cases written to be
awkward, and fails on any difference that is not classed below. It is a
module of its own (`lapilli.dev/test/promqldiff`), with Prometheus's latest
release and `lapilli.dev` through `replace lapilli.dev => ../..`; the root
`go.mod` and `go.sum` don't know it. Not a required check.

```sh
cd test/promqldiff
go test -mod=mod ./...                       # the corpus, the cases and the classes
go test -mod=mod -run '^$' -fuzz '^FuzzCompare$' -fuzztime 2m .   # the fuzz test
SURVEY=/tmp/survey.txt go test -mod=mod -run TestSurvey .         # every difference, classed or not, into a file
```

## What is compared

For an expression, `Compare` (diff.go, readers.go) gives each way the two
differ, and `Findings` the ones that aren't classed:

- Whether it is read at all: `rules.ParsedExpr`, against Prometheus with its
  default options, or with the option that prints unquoted UTF-8 names (3.17
  reads such names whatever it is; 3.16 reads them only behind a feature flag).
- What it holds, as facts that don't depend on brackets, precedence or the
  order of anything written in any order (the matchers of a selector, the
  labels of `by`, `on`, `group_left`): each selector's matchers, numbers (by
  magnitude: a sign is Prometheus's unary minus or a literal's own, and
  `parsediff` fuzzes the forms that are read as one), strings, functions,
  aggregations with their grouping, binary operators with `bool` and their
  vector matching, offsets, `@`, ranges, subquery steps. Lapilli's side is
  read from the form `ParsedExpr` writes (prom.go, lapilli.go). Durations are
  compared to the millisecond, since Prometheus reads a duration of seconds as
  a float (a few hundred nanoseconds off past 100 days).
- What each of the readers that read one thing says of it, where it says
  something: `rules.Selectors` (a selector with the offset and `@` that move
  where its data is read, a subquery's included), `content.Ranges`,
  `content.Gives`, `rules.Rule.Bounds`, `content.Absent`, `rules.Scope` (each
  selector, with the matcher it adds and nothing else changed), the selector
  and jobs `content.Ranges` gives, and the checks of the
  backtest port (`rules.Unalike`, `Selectors`, `Wide`, `Unnamed`, `Reach`),
  which must not take what Prometheus reads further back, with an `@`, with
  no step to a subquery, or of more than one metric a selector.

The corpus (corpus.go) is every `expr`, `query`, `expression` and fenced
`promql` in the repository's YAML, JSON, Markdown and shell files and in the
strings of its Go files, and cases.go is written by hand: hex and scientific
numbers, `Inf` and `NaN`, durations, `offset` (negative too) and `@ start()`
and `end()`, `bool`, `on` and `ignoring` with `group_left` and `group_right`
and their labels, `by` and `without` before and after, `topk`, `quantile` and
`count_values`, subqueries with and without a step, regular expression
matchers and `__name__`, quoted UTF-8 names, comments and whitespace,
`and`, `or` and `unless`, unary minus and `^`.

## Differences

A difference is a **bug** (Lapilli reads it otherwise, or reads what it
shouldn't: fixed, with a test in the main module), a **subset** (Lapilli
refuses what it doesn't read, and a refusal reads nothing as something else)
or **harmless** (a difference with no effect on what a rule fires or what a
backtest says). The classes the test finds are the ones in code spans below;
`TestClassesAreListed` fails for a class that isn't here, and for one here that
no case or corpus expression has. A reader that refuses what Prometheus reads
(`Selectors`, `Scope`) is a difference of its own, `selectors refused` or
`scope refused`.

### Bugs found, and fixed

| Reader | Expression | What it read | Prometheus |
|---|---|---|---|
| `Rule.Bounds` | `x > 010`, `x > 0_10` | a number, 10 | octal, 8; now no number (`00`, `05`, `007`, `08`, `09` read the same either way and keep theirs) |
| `Rule.Bounds` | `0 >/ x` | a comparison with 0 | `>/` trims a histogram; now none |
| `Selectors` | `x offset - 5m` | the selector `x offset -` | `x offset -5m` |
| `Selectors`, `Scope`, `content.Ranges` | `Expresión`, `x.y` | two selectors, `Expresi` and `n`; `x` and `y` | one name; now read whole (a label list, as in `sum by (service.name)`, was never split) |
| `Selectors`, `Scope` | `x offset 5m-y`, `x @ 5-y` | one selector, `x offset 5m-y` | `x offset 5m` minus `y` |
| `Selectors`, `Scope`, `ParsedExpr`, `Rule.Bounds` | `anchored`, `smoothed`, `bitand`, `bitor`, `bitxor` | metrics' names | a range's modifier, binary operators |
| `content.Gives` | `sum by ("'") (x)` | the label `""`, its quotes taken off whatever they were | `'`; now read as written, as the rest of lapilli reads a string, its escapes read |
| `ParsedExpr` | `x > 0x0e`, `0x1E` | the number 14, 30 | refused: its lexer takes the `e` for an exponent's; now refused |

### `subset / refused`: Prometheus reads it, Lapilli refuses it

Documented in `parsedExpr` and `Unalike`, or a refusal for the same reason:

- a duration written as an expression (`x[1h+30m]`, `x offset (5m)`,
  `x[step()]`), `x offset 0`, a bare number as a duration (`x[5]`, `x[5:5]`);
- `1_000`; `@` with a sign (`x @ -100`); a backtick string ending in `\`;
- a comment in a range's brackets (`x[5m # c\n]`), a `\r` that ends one;
- a metric named for a word of PromQL (`by`, `offset`, `sum`, `and`,
  `start`), which `ParsedExpr` refuses; dotted and non-ASCII names are read,
  whole, as Prometheus's lexer reads them (letters of any script, digits,
  `_`, `:` and `.`), and are not here;
- `0.5 >/ x` and `</`, the trim operators; `r%02d`, a leading-zero number
  with a unit.

### `harmless / types`: Lapilli reads it, Prometheus refuses it

Lapilli reads a grammar, with no table of functions and no types, so it
reads what Prometheus's checks of types, arguments, names and numbers
refuse: an unknown, removed or experimental function (`foo(x)`,
`holt_winters(...)`, `info(x)`), the wrong number of arguments (`topk(x)`,
`sum(x, y)`, `rate(x)`), a scalar where a vector is (`1 and x`, `1 == 1`
without `bool`, `a + bool b`, `a and on(x) group_left b`), a range or
subquery on what has none (`(x)[5m]`, `rate(x[5m]) offset 1h`, `x[1h:1m][10m:]`,
`[10m:0s]`, `x[0s]`), a selector with no non-empty matcher (`{}`,
`{x=~".*"}`), an `@` out of bounds, a regular expression that doesn't
compile, an empty label name, a number past what the lexer reads
(`0xffffffffffffffff`), LogQL in a rule file. The history refuses these,
with its own error, when it is asked, so no rule that Prometheus would
refuse to load fires differently; two such rules are read as different where
their text differs.

### `harmless / keyword labels`

`on(by, without)`, a label named for a word of PromQL: Prometheus refuses
`without` there, Lapilli reads it as a label.

### `harmless / selector text refused`

Only for the forms listed here: the text `Selectors` gives of a selector with
an offset or `@` that is a duration expression (`x offset (5m)`, `A offset++1*0`)
or `@ start ()` with a space is one a history refuses with an error; `Reach`
refuses the expression for the port. Any other selector text that Prometheus
doesn't read is a finding.

### `harmless / duration expressions`

`Selectors` and `Scope` of an expression that has an offset, a range or a step
written as an expression (`x offset (1*5m)`, `x[(5*1m)]`): they read the
selector and not the duration, which a history refuses with an error.

### `harmless / ranges not read`

`content.Ranges` reads the range of `rate(x[5m])` and not that of
`rate((x[5m]))` or of one with a comment in its brackets: it reads fewer,
never another.

### Not a difference

- `x > on() scalar(y)`: Lapilli keeps the `on()` that Prometheus drops, as a
  scalar has no labels to match, so two rules that differ only there are
  read apart, not as one. Finer, not different.
- A selector with a subquery after it takes the offset and `@` of the
  subquery in `Selectors` (`x[1h:5m] offset 1d` reads `x offset 1d`):
  the offset moves where `x`'s data is read.
- `{__name__="x", __name__="y"}`, two names by equality, is taken by the
  port: it matches what both match, which is no more than one metric.

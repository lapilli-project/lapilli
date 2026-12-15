package parsediff

import (
	"github.com/VictoriaMetrics/metricsql"
	"github.com/grafana/loki/v3/pkg/logql/syntax"
	"github.com/prometheus/prometheus/promql/parser"
)

// ParseProm is Prometheus's reading of expr with every feature flag off
// (PromSettings[0]), ok false where it refuses it (or panics, which is the
// parser's to answer for).
func ParseProm(expr string) (parser.Expr, bool) { return PromSettings[0].Parse(expr) }

// ParseMetricsQL is MetricsQL's reading of expr, ok false where it refuses it.
func ParseMetricsQL(expr string) (e metricsql.Expr, ok bool) {
	defer func() {
		if recover() != nil {
			e, ok = nil, false
		}
	}()
	e, err := metricsql.Parse(expr)
	return e, err == nil
}

// PromSetting is how Prometheus 3.17 is set up to read: its parser's options,
// which an operator turns on with feature flags. The parser takes them per
// instance: name validation is no longer the global model.NameValidationScheme
// (the grammar checks names against model.UTF8Validation, and from 3.17 the
// lexer reads Unicode letters and dots in unquoted names by default:
// EnableUnquotedUTF8Names, before 3.17 what let it, now only prints them
// unquoted, so the utf8-names settings read as the others do), and duration
// expressions have no flag (3.16 and later read them always, features.go
// registers them enabled).
type PromSetting struct {
	Name         string
	Options      parser.Options
	Experimental bool // has a flag that lets the parser read more than the default does
}

// PromSettings: the default (all off), the unquoted UTF-8 names feature
// flag, everything experimental (functions, and the fill modifiers of binary
// operators), and both.
var PromSettings = []PromSetting{
	{"default", parser.Options{}, false},
	{"utf8-names", parser.Options{EnableUnquotedUTF8Names: true}, false},
	{"experimental", parser.Options{EnableExperimentalFunctions: true, EnableBinopFillModifiers: true}, true},
	{"utf8-names+experimental", parser.Options{EnableExperimentalFunctions: true, EnableBinopFillModifiers: true, EnableUnquotedUTF8Names: true}, true},
}

// Parse is s's reading of expr, ok false where it refuses it (or panics).
func (s PromSetting) Parse(expr string) (e parser.Expr, ok bool) {
	defer func() {
		if recover() != nil {
			e, ok = nil, false
		}
	}()
	e, err := parser.NewParser(s.Options).ParseExpr(expr)
	return e, err == nil
}

// ParseLoki is Loki's reading of a LogQL expression (syntax.ParseExpr: the
// grammar and the checks a ruler applies to a rule's query), ok false where
// it refuses it or panics.
func ParseLoki(expr string) (e syntax.Expr, ok bool) {
	defer func() {
		if recover() != nil {
			e, ok = nil, false
		}
	}()
	e, err := syntax.ParseExpr(expr)
	return e, err == nil
}

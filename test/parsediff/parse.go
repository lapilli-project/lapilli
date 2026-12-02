package parsediff

import (
	"github.com/VictoriaMetrics/metricsql"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/promql/parser"
)

// ParseProm is Prometheus's reading of expr, ok false where it refuses it
// (or panics, which is the parser's to answer for).
func ParseProm(expr string) (e parser.Expr, ok bool) {
	defer func() {
		if recover() != nil {
			e, ok = nil, false
		}
	}()
	e, err := parser.ParseExpr(expr)
	return e, err == nil
}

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

// PromSetting is how Prometheus is set up to read: the validation of names
// (legacy or UTF-8) and its experimental features (functions, duration
// expressions), which an operator turns on with feature flags.
type PromSetting struct {
	Name         string
	Validation   model.ValidationScheme
	Experimental bool
}

var PromSettings = []PromSetting{
	{"legacy", model.LegacyValidation, false},
	{"utf8", model.UTF8Validation, false},
	{"legacy+experimental", model.LegacyValidation, true},
	{"utf8+experimental", model.UTF8Validation, true},
}

// Use sets Prometheus's parser to s, and returns what puts it back.
func (s PromSetting) Use() (restore func()) {
	//lint:ignore SA1019 Prometheus 3.5.0's parser reads this global; there is no option.
	oldScheme := model.NameValidationScheme
	oldFuncs, oldDur := parser.EnableExperimentalFunctions, parser.ExperimentalDurationExpr
	//lint:ignore SA1019 as above.
	model.NameValidationScheme = s.Validation
	parser.EnableExperimentalFunctions, parser.ExperimentalDurationExpr = s.Experimental, s.Experimental
	return func() {
		//lint:ignore SA1019 as above.
		model.NameValidationScheme = oldScheme
		parser.EnableExperimentalFunctions, parser.ExperimentalDurationExpr = oldFuncs, oldDur
	}
}

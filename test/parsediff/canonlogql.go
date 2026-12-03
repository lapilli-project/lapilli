package parsediff

import (
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/grafana/loki/v3/pkg/logql/syntax"
)

// CanonLoki is a Loki AST as an S-expression, compared structurally. Unlike
// CanonProm it does not walk Loki's node types one by one: a node a release
// adds, or a field of a node that a walk of mine did not name (Loki holds
// some in unexported fields: a drop's and a keep's matchers, a rate's
// error), would be left out of a printer written by hand, and two ASTs that
// differ there would read as one. Here every field of every node is
// written, by reflection, exported or not, and only what is no part of what
// a query means is left out: the compiled forms of a regular expression
// (*regexp.Regexp, labels.FastRegexMatcher), which hold the pattern's
// string that is written beside them, and what a Go value can't be written
// as (functions, channels). String() is not used: it is Loki's printer,
// and what two different ASTs print alike is just what is to be found.
//
// What it keeps apart is what Loki holds apart, but for what a query does
// not depend on: a stream selector's matchers and a grouping's labels are
// sorted (a set), a number is by its value (-0 is not 0, any NaN is one),
// and a node reached by a pointer is written as what it points to.
func CanonLoki(e syntax.Expr) string {
	var b strings.Builder
	lokiWrite(&b, reflect.ValueOf(e), 0)
	return b.String()
}

// Fields whose elements are a set: their order is no part of the query.
var lokiSets = map[string]bool{"Groups": true, "MatchingLabels": true, "Include": true}

const lokiDepth = 1000

func lokiSkip(t reflect.Type) bool {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return true
	}
	switch t.Name() {
	case "Regexp", "FastRegexMatcher", "Once", "Mutex", "RWMutex":
		return true
	}
	return false
}

func lokiWrite(b *strings.Builder, v reflect.Value, depth int) {
	if depth > lokiDepth {
		b.WriteString("deep")
		return
	}
	switch v.Kind() {
	case reflect.Invalid:
		b.WriteString("nil")
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		if v.Kind() == reflect.Interface {
			// The dynamic type is written by the struct below; a named
			// non-struct (MultiStageExpr, a slice) by its own case.
			lokiWrite(b, v.Elem(), depth+1)
			return
		}
		lokiWrite(b, v.Elem(), depth+1)
	case reflect.Struct:
		b.WriteString("(" + v.Type().String())
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if lokiSkip(f.Type) {
				continue
			}
			b.WriteString(" " + f.Name + "=")
			if lokiSets[f.Name] {
				lokiSet(b, v.Field(i), depth)
				continue
			}
			lokiWrite(b, v.Field(i), depth+1)
		}
		b.WriteString(")")
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			b.WriteString("[]")
			return
		}
		el := v.Type().Elem()
		if el.Kind() == reflect.Ptr && el.Elem().Name() == "Matcher" {
			lokiSet(b, v, depth) // a stream selector's matchers, or a label filter's
			return
		}
		b.WriteString("[")
		for i := 0; i < v.Len(); i++ {
			if i > 0 {
				b.WriteString(" ")
			}
			lokiWrite(b, v.Index(i), depth+1)
		}
		b.WriteString("]")
	case reflect.Map:
		keys := v.MapKeys()
		parts := make([]string, len(keys))
		for i, k := range keys {
			var kb, vb strings.Builder
			lokiWrite(&kb, k, depth+1)
			lokiWrite(&vb, v.MapIndex(k), depth+1)
			parts[i] = kb.String() + ":" + vb.String()
		}
		sort.Strings(parts)
		b.WriteString("{" + strings.Join(parts, " ") + "}")
	case reflect.String:
		b.WriteString(strconv.Quote(v.String()))
	case reflect.Bool:
		b.WriteString(strconv.FormatBool(v.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b.WriteString(strconv.FormatInt(v.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		b.WriteString(strconv.FormatUint(v.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		b.WriteString(canonNum(v.Float()))
	default:
		b.WriteString("?" + v.Kind().String())
	}
}

// lokiSet writes a slice's elements sorted.
func lokiSet(b *strings.Builder, v reflect.Value, depth int) {
	parts := make([]string, v.Len())
	for i := range parts {
		var eb strings.Builder
		lokiWrite(&eb, v.Index(i), depth+1)
		parts[i] = eb.String()
	}
	sort.Strings(parts)
	b.WriteString("{" + strings.Join(parts, " ") + "}")
}

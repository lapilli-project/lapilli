package serve

import (
	"fmt"
	"math"
)

// shareText is a share, from 0 to 1, as every page says it in percent: one
// way, so that a number never says what the badge beside it doesn't.
//
//   - Under half a percent, but not none, is "<1%", not "0%": one firing in
//     221 caught something, next to "Caught 1".
//   - From 99.5% to, but not, all is ">99%", not "100%".
//   - Under line, a bar the share is compared to (the noisy line, 0 for
//     none), it is rounded down only where rounding as usual would reach the
//     line: 19.57% under a 20% line reads 19%, never the line it is under;
//     1.65% reads 2%.
//   - Otherwise it is rounded, half to even.
func shareText(p, line float64) string { return percentText(100*p, 100*line) }

// percentText is shareText of a share given in percent, as n of all is
// worked out in pctAt, so that the rounding is that of the sum itself.
func percentText(x, line float64) string {
	switch {
	case x <= 0:
		return "0%"
	case x < 0.5:
		return "<1%"
	case x >= 100:
		return "100%"
	case x >= 99.5:
		return ">99%"
	case line > 0 && x < line && math.RoundToEven(x) >= line:
		return fmt.Sprintf("%d%%", int(math.Floor(x+1e-9)))
	}
	return fmt.Sprintf("%.0f%%", x)
}

// pctAt is n of all as a share, "–" for none, read against line.
func pctAt(n, of int, line float64) string {
	if of == 0 {
		return "–"
	}
	return percentText(100*float64(n)/float64(of), 100*line)
}

// numText is a count as a page shows it in a language: grouped in
// thousands, with the language's own mark (1,738; 1.738 in Spanish). One
// helper for every count a page shows alone; a count inside a sentence is
// said by the sentence.
func numText(lang string, v any) string {
	var n int64
	switch x := v.(type) {
	case int:
		n = int64(x)
	case int64:
		n = x
	default:
		return fmt.Sprint(v)
	}
	neg, u := n < 0, uint64(n)
	if neg {
		u = uint64(-n)
	}
	s := fmt.Sprintf("%d", u)
	if len(s) > 3 {
		sep := ","
		if lang == "es" {
			sep = "."
		}
		var b []byte
		for i, c := range []byte(s) {
			if i > 0 && (len(s)-i)%3 == 0 {
				b = append(b, sep...)
			}
			b = append(b, c)
		}
		s = string(b)
	}
	if neg {
		s = "-" + s
	}
	return s
}

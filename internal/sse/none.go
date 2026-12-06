package sse

import "math"

// noneBits is the bits of None: a quiet NaN with a payload of its own, which
// no number read from a data source or made by arithmetic is (those are
// math.NaN's bits, or the machine's default NaN).
const noneBits = 0x7FF8_0000_6E6F_6E65

// None is a value that isn't a number: Grafana's nil *float64, which its
// math keeps apart from NaN (docs/design/states.md, section 9). It is stored
// where any value is, an item's V and a series' points, so an Item stays the
// size it was. Nothing here relies on how the hardware carries a NaN's
// payload through arithmetic: a place that computes on a value tests IsNone
// first and says what Grafana says, and a NaN that comes out of arithmetic
// is made math.NaN() (plain), so a payload never comes back by chance.
var None = math.Float64frombits(noneBits)

// IsNone reports whether v is None, by its bits; NaN is not.
func IsNone(v float64) bool { return math.Float64bits(v) == noneBits }

// Plain is v with a NaN made math.NaN(): the NaN Grafana's arithmetic gives
// where it gives one, carrying no payload that could pass for None.
func Plain(v float64) float64 {
	if v != v {
		return math.NaN()
	}
	return v
}

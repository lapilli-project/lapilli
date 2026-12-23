// Package jsontext makes JSON ready for a YAML reader.
package jsontext

import (
	"bytes"
	"encoding/json"
	"unicode/utf16"
	"unicode/utf8"
)

// ForYAML is b, and where b is JSON that escapes a character past U+FFFF, an
// emoji for one, as JSON does, with two escapes (\ud83d\udea8), it is b with
// the character itself: YAML, which reads the rest of JSON, refuses half a
// character. One half without its other is U+FFFD, as encoding/json has it.
// A byte order mark before it is kept. Anything else, YAML with such text in it among it, is left as it is.
func ForYAML(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\ud`)) && !bytes.Contains(b, []byte(`\uD`)) || !json.Valid(bytes.TrimPrefix(b, []byte("\uFEFF"))) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		// In JSON a backslash is always the start of an escape.
		if b[i] != '\\' {
			out = append(out, b[i])
			i++
			continue
		}
		r := unit(b[i:])
		if !utf16.IsSurrogate(r) {
			out = append(out, b[i], b[i+1])
			i += 2
			continue
		}
		i += 6
		both := utf16.DecodeRune(r, unit(b[i:]))
		if both != utf8.RuneError {
			i += 6
		}
		out = utf8.AppendRune(out, both)
	}
	return out
}

// unit is the code unit of the \uXXXX that b begins with, or -1.
func unit(b []byte) rune {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return -1
	}
	var r rune
	for _, c := range b[2:6] {
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c -= 'a' - 10
		case 'A' <= c && c <= 'F':
			c -= 'A' - 10
		default:
			return -1
		}
		r = r<<4 | rune(c)
	}
	return r
}

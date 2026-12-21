package main

import (
	"fmt"
	"io"
	"log/slog"
)

// logFormats are what --log-format takes, "text" being the default.
const logFormats = "text or json"

// checkLogFormat refuses a --log-format that isn't text or json.
func checkLogFormat(val string) error {
	if val != "text" && val != "json" {
		return fmt.Errorf("--log-format %s: want %s", val, logFormats)
	}
	return nil
}

// newLogHandler is the log's handler on w. Text is slog's, as it always was.
// JSON is slog's, one object a line, with the keys a log collector reads:
// level (slog's), severity (Google Cloud's word for it) and message in place
// of msg, in that order after time. An attribute of the caller's own named
// msg or level stays what it is in a group; one named msg outside of a group
// can't be told from slog's, and is renamed too.
func newLogHandler(w io.Writer, level slog.Level, format string) slog.Handler {
	if format != "json" {
		return slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
	}
	return slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: replaceJSONAttr})
}

func replaceJSONAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 {
		switch a.Key {
		case slog.LevelKey:
			if l, ok := a.Value.Any().(slog.Level); ok {
				// An empty key makes the group's members the line's own. They
				// pass through here again, as a string each, so not a Level.
				return slog.Group("", slog.String(slog.LevelKey, l.String()), slog.String("severity", severity(l)))
			}
		case slog.MessageKey:
			a.Key = "message"
			return a
		}
	}
	// A duration is written as its text, 1h0m0s, as the text format does,
	// and not as nanoseconds.
	if a.Value.Kind() == slog.KindDuration {
		return slog.String(a.Key, a.Value.Duration().String())
	}
	return a
}

// severity is a level in the words of Google Cloud's LogSeverity.
func severity(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "ERROR"
	case l >= slog.LevelWarn:
		return "WARNING"
	case l >= slog.LevelInfo:
		return "INFO"
	}
	return "DEBUG"
}

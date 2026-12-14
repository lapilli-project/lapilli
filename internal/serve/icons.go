package serve

import (
	"embed"
	"fmt"
	"html/template"
	"strings"
)

// The pages' icons are Lucide's (ISC, static/LICENSE-Lucide.txt), kept
// stripped to their shapes and written inline, so the Content-Security-
// Policy needs nothing more. Each is decorative: its page's name beside it
// carries the meaning.
//
//go:embed icons/*.svg
var iconFiles embed.FS

// pageIcon is the icon of each page of the sidebar: the same on its empty
// state and on its card under Administration.
var pageIcon = map[string]string{
	"overview": "layout-dashboard", "goals": "flag", "rules": "bell-ring", "incidents": "siren", "firings": "clock",
	"tasks": "list-checks", "proposals": "git-pull-request", "outcomes": "target", "windows": "moon", "marked": "calendar-range",
	"manage": "layout-grid", "teams": "users", "roles": "key-round", "sourcelist": "database", "runs": "rotate-cw",
	"reports": "calendar-clock", "activity": "scroll-text", "settings": "settings", "orphans": "eraser",
	"notifications": "send", "search": "search",
}

// icon is the inline SVG of a Lucide icon by its name, or by the name of a
// page: an unknown name is an error, so that a page naming one that isn't
// there fails to draw, and a test.
func icon(name string) (template.HTML, error) {
	if p, ok := pageIcon[name]; ok {
		name = p
	}
	b, err := iconFiles.ReadFile("icons/" + name + ".svg")
	if err != nil {
		return "", fmt.Errorf("icon %q: not in icons/", name)
	}
	return template.HTML(strings.TrimSpace(string(b))), nil
}

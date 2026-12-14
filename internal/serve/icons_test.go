package serve

import (
	"io/fs"
	"strings"
	"testing"
)

// Every page of the sidebar has an icon, and every icon named is there,
// written as the stylesheet draws it.
func TestPageIcons(t *testing.T) {
	parallel(t)
	for _, g := range navLayout {
		for _, it := range g.items {
			if _, err := icon(it.page); err != nil {
				t.Errorf("%s: %v", it.name, err)
			}
		}
	}
	for page, name := range pageIcon {
		if _, err := icon(name); err != nil {
			t.Errorf("%s: %v", page, err)
		}
	}
	if _, err := icon("no-such-icon"); err == nil {
		t.Error("an unknown icon should be an error, not nothing")
	}
	ents, err := fs.ReadDir(iconFiles, "icons")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, _ := iconFiles.ReadFile("icons/" + e.Name())
		s := string(b)
		const open = `<svg class="ic" viewBox="0 0 24 24" aria-hidden="true" focusable="false">`
		// The stylesheet sets the size and the stroke: only the shapes are kept.
		if !strings.HasPrefix(s, open) || !strings.HasSuffix(s, "</svg>") || strings.Contains(s, "stroke") || strings.Contains(s, "<svg") && strings.Count(s, "<svg") > 1 {
			t.Errorf("%s: not stripped to its shapes: %.80s", e.Name(), s)
		}
	}
}

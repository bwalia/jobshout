package receptionist

import (
	"regexp"
	"slices"
	"strings"
)

// maxHint bounds the hint: the recogniser reads about 220 tokens of it.
const maxHint = 700

// reNamed finds names and initials inside a sentence: "Dell", "RTX PRO".
var reNamed = regexp.MustCompile(`[a-z0-9,] ((?:[A-Z][\w-]+)(?: [A-Z][\w-]+)*)`)

// hint is what callers of b are likely to say, for the speech recogniser: the
// titles of what it has approved, and the names in them. Without it "Dell" is
// heard as "their" and "VAT" as "bat".
func hint(b *Business, entries []Entry, quotes []Quote) string {
	out := b.Name + "."
	for i := range quotes {
		if t := " " + quotes[i].Title + "."; quotes[i].Approved && len(out)+len(t) < maxHint/3 {
			out += t
		}
	}
	var names []string
	for i := range entries {
		e := &entries[i]
		if !e.Approved {
			continue
		}
		for _, m := range reNamed.FindAllStringSubmatch(e.Body, -1) {
			if !slices.Contains(names, m[1]) && !strings.Contains(e.Title, m[1]) {
				names = append(names, m[1])
			}
		}
	}
	tail := ""
	for _, n := range names {
		if len(tail)+len(n) > maxHint/3 {
			break
		}
		tail += ", " + n
	}
	if tail != "" {
		tail = " " + tail[2:] + "."
	}
	for i := range entries {
		e := &entries[i]
		t := strings.TrimSpace(e.Title)
		if !e.Approved || t == "" {
			continue
		}
		if !strings.HasSuffix(t, "?") {
			t += "."
		}
		if len(out)+len(t)+len(tail) >= maxHint {
			break
		}
		out += " " + t
	}
	return out + tail
}

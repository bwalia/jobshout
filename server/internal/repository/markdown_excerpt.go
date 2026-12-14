package repository

import (
	"regexp"
	"strings"
)

var (
	mdLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdMarks  = regexp.MustCompile("[*_`~]+")
	mdFootRe = regexp.MustCompile(`\[\^?\d+\]`)
)

// markdownExcerpt is the article's first real paragraph as plain text,
// clipped at a word to about max characters: what a list card shows.
func markdownExcerpt(md string, max int) string {
	for _, para := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n\n") {
		p := strings.TrimSpace(para)
		if p == "" || strings.HasPrefix(p, "#") || strings.HasPrefix(p, "!") || strings.HasPrefix(p, "|") ||
			strings.HasPrefix(p, "```") || strings.HasPrefix(p, "<") || strings.HasPrefix(p, "---") {
			continue
		}
		p = mdLink.ReplaceAllString(p, "$1")
		p = mdFootRe.ReplaceAllString(p, "")
		p = mdMarks.ReplaceAllString(p, "")
		p = strings.TrimLeft(p, "> -")
		p = strings.Join(strings.Fields(p), " ")
		if len([]rune(p)) < 40 {
			continue
		}
		r := []rune(p)
		if len(r) <= max {
			return p
		}
		cut := string(r[:max])
		if i := strings.LastIndex(cut, " "); i > max/2 {
			cut = cut[:i]
		}
		return strings.TrimRight(cut, ",;:.") + "…"
	}
	return ""
}

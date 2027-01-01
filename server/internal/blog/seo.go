package blog

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jobshout/server/internal/model"
)

// Search fields. They used to be by-products: the headline, and the article's
// first 160 characters cut mid-sentence. Now the plan writes them, and the
// pipeline keeps only ones that fit a search page whole.

const (
	// maxSEOTitle is what a search page shows of a title before "…".
	maxSEOTitle = 65
	// minSEODescription and maxSEODescription bound a description worth
	// showing and short enough to be shown whole.
	minSEODescription = 70
	maxSEODescription = 160
	maxSEOPhrase      = 80
)

// seoAsk is the plan prompt's request for the search fields.
const seoAsk = `   Also "seo", what a search page shows for this article:
   - "phrase": the 2-6 words someone with this problem would type. Plain
     words, not a slogan; use the technology's real name.
   - "title": under 60 characters, the phrase near the front, a plain promise
     of what the page gives. It may differ from the article's title.
   - "description": one or two complete sentences, 120-155 characters, that
     answer the search and say what the reader will be able to do. No
     "In this article", no question, no figure that no finding states.
   One section heading uses the phrase, or close to it, where it reads naturally.`

// planSearch is the plan's search fields, decoded tolerantly.
type planSearch model.ArticleSEO

func (s *planSearch) UnmarshalJSON(b []byte) error {
	var raw map[string]flexibleString
	if json.Unmarshal(b, &raw) != nil {
		return nil // a hint in an odd shape must not fail the run
	}
	*s = planSearch{Phrase: raw["phrase"].String(), Title: raw["title"].String(), Description: raw["description"].String()}
	return nil
}

var seoCitation = regexp.MustCompile(`\s*\[\d+(?:\s*,\s*\d+)*\]`)

// planSEO is the plan's search fields, each one dropped when it would not show
// whole: the post then falls back to its title and its opening words.
func planSEO(plan *writePlan) model.ArticleSEO {
	clean := func(s string) string {
		s = strings.Trim(strings.Join(strings.Fields(seoCitation.ReplaceAllString(s, "")), " "), "\"*`# ")
		if strings.ContainsAny(s, "<>") || s == "..." {
			return ""
		}
		return s
	}
	out := model.ArticleSEO{Phrase: clean(plan.SEO.Phrase), Title: clean(plan.SEO.Title), Description: clean(plan.SEO.Description)}
	if utf8.RuneCountInString(out.Phrase) > maxSEOPhrase {
		out.Phrase = ""
	}
	if utf8.RuneCountInString(out.Title) > maxSEOTitle {
		out.Title = ""
	}
	out.Description = wholeSentences(out.Description, maxSEODescription)
	if utf8.RuneCountInString(out.Description) < minSEODescription {
		out.Description = ""
	}
	return out
}

// wholeSentences is as many of s's leading sentences as fit in limit
// characters, or "" when the first one does not.
func wholeSentences(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	out := ""
	for _, sentence := range sentences(s) {
		next := strings.TrimSpace(out + " " + sentence)
		if utf8.RuneCountInString(next) > limit {
			break
		}
		out = next
	}
	return out
}

// searchNote tells the writer what the article should be found for.
func searchNote(plan *writePlan) string {
	phrase := planSEO(plan).Phrase
	if phrase == "" {
		return ""
	}
	return "\nSEARCH PHRASE: " + phrase + "\nReaders arrive by searching for this. Answer it in the first two sentences, and use\n" +
		"the phrase naturally in the opening and one H2. Never repeat it for its own sake.\n"
}

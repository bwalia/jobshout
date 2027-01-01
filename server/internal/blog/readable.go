package blog

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jobshout/server/internal/audience"
)

// Readability checks for readers whose profile is written for phones
// (audience.Profile.Phone). The prompt asks for all of this too; these are
// counted here because a model asked to count does not, and they go to the
// revision as named problems, like the reviewer's.

const (
	// A phone shows about 9 words of body text a line: 75 is 8 lines.
	maxParagraphWords = 75
	maxTableColumns   = 3
	// Longer code lines have to be dragged sideways to be read.
	maxCodeLine = 64
	// maxEachIssue is how many places one kind of problem is reported for, so
	// a long list does not crowd out the reviewer's.
	maxEachIssue = 4
)

// stockPhrases are wordings that mark a page as machine-written filler.
var stockPhrases = regexp.MustCompile(`(?i)\b(delv(?:e|es|ing)|ever-(?:evolving|changing)|fast-(?:paced|moving) (?:world|landscape)|in today's|game[- ]chang(?:er|ing)|seamless(?:ly)?|unlock(?:s|ing)? the|harness(?:es|ing)? the power|paradigm shift|it(?:'|’)s (?:important|worth) (?:to note|noting)|at the end of the day|the landscape of|cutting-edge|best-in-class|supercharge[sd]?)\b`)

// notJust is the "it isn't X, it's Y" turn models end paragraphs on.
var notJust = regexp.MustCompile(`(?i)\b(?:it(?:'|’)s|this is|that(?:'|’)s) not (?:just |merely |only )?[^.;,]{2,60}[,;—–-]+ ?(?:it(?:'|’)s|this is|that(?:'|’)s) `)

// sectorWords are industries a writer given a list of them names in a row.
var sectorWords = regexp.MustCompile(`(?i)\b(banking|banks?|healthcare|health ?tech|hospitals?|fintech|financial services|education|ed ?tech|schools?|universit(?:y|ies)|tax returns?|supermarkets?|retail(?:ers)?|manufacturing|manufacturers)\b`)

// inventedStory is a heading that passes an example off as a real event.
var inventedStory = regexp.MustCompile(`(?i)\b(?:case study|success story|real[- ]world (?:scenario|example|story|case))\b`)

// readabilityIssues lists what a phone reader would stumble on in markdown,
// worded as the reviewer's issues are. Nil for a profile not written for
// phones.
func readabilityIssues(markdown string, reader audience.Profile) []string {
	if !reader.Phone {
		return nil
	}
	var issues []string
	count := map[string]int{}
	add := func(kind, format string, args ...any) {
		if count[kind]++; count[kind] <= maxEachIssue {
			issues = append(issues, fmt.Sprintf(format, args...))
		}
	}
	for _, block := range readingBlocks(markdown) {
		t := strings.TrimSpace(block)
		switch {
		case strings.HasPrefix(t, "```mermaid"), strings.HasPrefix(t, "```illustration"):
		case strings.HasPrefix(t, "```"):
			for _, line := range strings.Split(t, "\n") {
				if n := utf8.RuneCountInString(strings.TrimRight(line, " \t")); n > maxCodeLine {
					add("code", "A code line is %d characters and cannot be read on a phone: break it so every line is at most %d, keeping the code valid. It starts %q.",
						n, maxCodeLine, startOf(line))
				}
			}
		case strings.HasPrefix(t, "|"):
			head, _, _ := strings.Cut(t, "\n")
			if n := strings.Count(strings.Trim(strings.ReplaceAll(head, `\|`, ""), "| "), "|") + 1; n > maxTableColumns {
				add("table", "The table headed %q has %d columns, too wide for a phone: keep at most %d, or turn it into a list with one short heading for each row.",
					startOf(head), n, maxTableColumns)
			}
		case isProse(t):
			if n := wordCount(t); n > maxParagraphWords {
				add("paragraph", "The paragraph starting %q is %d words: split it, or turn it into a list. No paragraph is over %d words.",
					startOf(t), n, maxParagraphWords)
			}
		}
		if strings.HasPrefix(t, "```") {
			continue
		}
		if m := stockPhrases.FindString(t); m != "" {
			add("stock", "%q is a stock phrase, in the block starting %q: say the plain thing instead.", m, startOf(t))
		}
		if m := notJust.FindString(t); m != "" {
			add("not-just", "The sentence with %q sets up a straw man to knock down: state the point directly.", strings.TrimSpace(m))
		}
		for _, s := range sentences(t) {
			seen := map[string]bool{}
			for _, w := range sectorWords.FindAllString(s, -1) {
				seen[strings.ToLower(w)] = true
			}
			if len(seen) >= 3 {
				add("sectors", "The sentence starting %q lists industries instead of saying something: delete the list, or replace it with one worked example.", startOf(s))
			}
		}
	}
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(line, "#") && inventedStory.MatchString(line) {
			add("story", "The heading %q presents an example as something that happened: unless a numbered source tells it, say it is a made-up example and drop any claimed results.", startOf(line))
		}
	}
	if last := reader.LastSection; last != "" {
		past := false
		for _, h := range h2s(markdown) {
			switch {
			case strings.EqualFold(h, last):
				past = true
			case past && !strings.EqualFold(h, "References"):
				issues = append(issues, fmt.Sprintf("The section %q comes after %q, which must be last: move what it adds into the section it belongs to, or delete it if it only repeats.", h, last))
			}
		}
	}
	lower := strings.ToLower(markdown)
	for _, part := range reader.Parts {
		if !strings.Contains(lower, strings.ToLower(part.Marker)) {
			issues = append(issues, "Missing: "+part.Ask)
		}
	}
	return issues
}

// readingBlocks is splitBlocks with code fences, tables and list items taken
// apart from text written against them without a blank line between, as models
// often do, so each is measured as what it is.
func readingBlocks(markdown string) []string {
	var out []string
	for _, b := range splitBlocks(markdown) {
		var cur []string
		kind := ""
		flush := func() {
			if len(cur) > 0 {
				out = append(out, strings.Join(cur, "\n"))
				cur = nil
			}
		}
		inFence := false
		for _, line := range strings.Split(b, "\n") {
			t := strings.TrimSpace(line)
			next := "text"
			switch {
			case inFence || strings.HasPrefix(t, "```"):
				next = "fence"
			case strings.HasPrefix(t, "|"):
				next = "table"
			case listItem.MatchString(t):
				next = "item"
			case kind == "item" && line != t:
				next = "item" // an item's own continuation line
			}
			opens := next == "fence" && !inFence
			if next != kind || opens || (next == "item" && listItem.MatchString(t)) {
				flush()
			}
			kind = next
			cur = append(cur, line)
			if strings.HasPrefix(t, "```") {
				inFence = !inFence
			}
		}
		flush()
	}
	return out
}

// h2s is the draft's H2 headings in order, outside code.
func h2s(markdown string) []string {
	var out []string
	for _, b := range readingBlocks(markdown) {
		if strings.HasPrefix(strings.TrimSpace(b), "```") {
			continue
		}
		for _, line := range strings.Split(b, "\n") {
			if h, ok := strings.CutPrefix(line, "## "); ok {
				out = append(out, strings.TrimSpace(h))
			}
		}
	}
	return out
}

// startOf is the first few words of s, to name a place in the draft.
func startOf(s string) string { return replySnippet(s, 50) }

// isProse reports whether a block is a paragraph rather than a heading, list,
// table, quote, image, code or an interactive block's line.
func isProse(t string) bool {
	if t == "" || listItem.MatchString(t) {
		return false
	}
	return !strings.ContainsRune("#`|>!", rune(t[0])) && !strings.HasPrefix(t, "[[")
}

// sentences splits s after ., ! or ? followed by a space and a capital,
// keeping each one's citations with it. A full stop inside code, a version or
// "e.g." is not followed by both, or is an abbreviation skipped here.
func sentences(s string) []string {
	r := []rune(s)
	var out []string
	start, inCode := 0, false
	for i := 0; i < len(r); i++ {
		if r[i] == '`' {
			inCode = !inCode
		}
		if inCode || !strings.ContainsRune(".!?", r[i]) {
			continue
		}
		end := i + 1
		for end < len(r) && strings.ContainsRune(`"”’')*_`, r[end]) {
			end++
		}
		// Citations written after the stop belong to the sentence before it.
		if m := trailingCitation.FindString(string(r[end:min(end+24, len(r))])); m != "" {
			end += utf8.RuneCountInString(m)
		}
		if end >= len(r) || !unicode.IsSpace(r[end]) || abbreviation.MatchString(string(r[max(start, i-6):i+1])) {
			continue
		}
		next := end
		for next < len(r) && unicode.IsSpace(r[next]) {
			next++
		}
		if next < len(r) && !unicode.IsUpper(r[next]) && !unicode.IsDigit(r[next]) && !strings.ContainsRune("`*_\"“[", r[next]) {
			continue
		}
		out = append(out, strings.TrimSpace(string(r[start:end])))
		start, i = next, next-1
	}
	if rest := strings.TrimSpace(string(r[start:])); rest != "" {
		out = append(out, rest)
	}
	return out
}

var (
	trailingCitation = regexp.MustCompile(`^(?: ?\[\d+(?:, ?\d+)*\])+`)
	abbreviation     = regexp.MustCompile(`(?:\b(?:e\.g|i\.e|etc|vs|cf|Dr|Mr|Ms|Mrs|St|No|Inc|Ltd|approx)|\b[A-Z])\.$`)
)

// splitLongParagraphs breaks a paragraph still over maxParagraphWords between
// two sentences, as evenly as they allow, until each part fits. It changes no
// words, so it is safe on text nobody will review again.
func splitLongParagraphs(markdown string) string {
	blocks := splitBlocks(markdown)
	out := make([]string, 0, len(blocks))
	for _, b := range blocks {
		// Only a block that is nothing but text: one with a fence, list or
		// heading against it is left as written.
		if len(readingBlocks(b)) != 1 || !isProse(strings.TrimSpace(b)) || strings.Contains(b, "\n#") {
			out = append(out, b)
			continue
		}
		out = append(out, splitParagraph(b)...)
	}
	return strings.Join(out, "\n\n")
}

func splitParagraph(p string) []string {
	total := wordCount(p)
	if total <= maxParagraphWords {
		return []string{p}
	}
	ss := sentences(p)
	if len(ss) < 2 {
		return []string{p}
	}
	best, bestGap, words := 1, total, 0
	for i := 0; i < len(ss)-1; i++ {
		words += wordCount(ss[i])
		gap := total - 2*words
		if gap < 0 {
			gap = -gap
		}
		if gap < bestGap {
			best, bestGap = i+1, gap
		}
	}
	return append(splitParagraph(strings.Join(ss[:best], " ")), splitParagraph(strings.Join(ss[best:], " "))...)
}

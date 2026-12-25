package receptionist

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// This file reads what callers say and shapes what they hear. It is all
// rules, no model: names, numbers and yes/no must work when the model is slow
// or down, because that is when a caller is asked to leave a message.

var (
	reYes      = regexp.MustCompile(`(?i)^\W*(yes|yeah|yep|yup|ya|sure|correct|right|that'?s (right|correct|it|fine)|please( do)?|ok(ay)?|go ahead|perfect|it is|of course|absolutely)\b`)
	reNo       = regexp.MustCompile(`(?i)^\W*(no|nope|nah|not (really|quite|right)|wrong|incorrect|that'?s (not|wrong))\b`)
	reBye      = regexp.MustCompile(`(?i)(\b(good ?bye|bye)\b|^\W*(no,? )?(thanks?,? |thank you,? )?(that'?s|that is|that'?ll be) (all|everything|it)\b|^\W*nothing else\b|\b(end|finish|cut|disconnect|drop) (the |this |my )?call\b|\bhang up\b)`)
	reCancel   = regexp.MustCompile(`(?i)\b(never ?mind|forget it|cancel that|don'?t bother|leave it|let it go)\b`)
	reMessage  = regexp.MustCompile(`(?i)\b((leave|take|pass on|give (him|her|them)) (you )?(a|my|the)? ?message|(call|ring|phone|get back to) me( back)?|(have|get|ask) (someone|somebody|him|her|them) (to )?(call|ring|phone))\b`)
	rePerson   = regexp.MustCompile(`(?i)(\b(speak|talk|chat|spoke) (to|with) |\bput me (through|on)\b|\btransfer me\b|\b(real|actual) (person|human)\b|\boperator\b|\bget me (a|the|your) (person|human|manager)\b)`)
	reAreYouAI = regexp.MustCompile(`(?i)(\bam i (speaking|talking|chatting) (to|with)\b|\b(are|is) (you|this) (a |an |even )?(real|human|person|robot|bot|ai|a\.i\.|machine|computer|recording)\b)`)
	reNotName  = regexp.MustCompile(`(?i)^(sorry|hello|hi|hey|pardon|what|um+|er+|well|thanks?|thank you|message|a message)$`)
	reQuestion = regexp.MustCompile(`(?i)(\?\s*$|^\W*(do|does|did|are|is|can|could|would|will|what|when|where|which|why|how|who)\b)`)
	reNameIs   = regexp.MustCompile(`(?i)\b(my name'?s|my name is|the name'?s|the name is|you can call me)\s+`)
	reName     = regexp.MustCompile(`(?i)^\W*((hi|hello|yes|yeah|sure|sorry|ok(ay)?|um+|er+|well)\W+)*(my name'?s|my name is|the name'?s|the name is|it'?s|it is|this is|i'?m|i am|you can call me|call me)\s+`)
)

// "Okay, let it go" is not a yes.
func isYes(s string) bool {
	return reYes.MatchString(s) && !reNo.MatchString(s) && !reCancel.MatchString(s)
}
func isNo(s string) bool { return reNo.MatchString(s) }

// parseName takes the name out of "Hi, my name is Sam Taylor." It returns ""
// when the words do not look like a name.
func parseName(s string) string {
	// "Can I leave a message? My name is Sam": the name is what follows.
	if at := reNameIs.FindAllStringIndex(s, -1); at != nil {
		s = s[at[len(at)-1][1]:]
	}
	s = reName.ReplaceAllString(strings.TrimSpace(s), "")
	s = strings.Trim(s, " .,!?;:\"")
	if i := strings.IndexAny(s, ".,;!?"); i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > 5 || len(s) > 80 {
		return ""
	}
	for _, r := range s {
		if unicode.IsDigit(r) {
			return ""
		}
	}
	if isYes(s) || isNo(s) || reNotName.MatchString(s) {
		return ""
	}
	return s
}

var digitWords = map[string]string{
	"zero": "0", "oh": "0", "o": "0", "nought": "0", "one": "1", "two": "2", "to": "2", "too": "2", "three": "3",
	"four": "4", "for": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9",
}

// spokenDigits reads a phone number however it was transcribed: "07700 900
// 123", "oh double seven zero zero", "plus four four".
func spokenDigits(s string) string {
	var b strings.Builder
	repeat := 1
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+'
	}) {
		switch w {
		case "double":
			repeat = 2
			continue
		case "treble", "triple":
			repeat = 3
			continue
		case "plus":
			b.WriteByte('+')
			continue
		}
		d := digitWords[w]
		if d == "" {
			for _, r := range w {
				if (r >= '0' && r <= '9') || (r == '+' && b.Len() == 0) {
					d += string(r)
				}
			}
		}
		if len(d) > 0 && repeat > 1 {
			d = strings.Repeat(d[:1], repeat) + d[1:]
		}
		b.WriteString(d)
		repeat = 1
	}
	return b.String()
}

// parsePhone returns the phone number in s, or "".
func parsePhone(s string) string {
	n, err := NormaliseNumber(spokenDigits(s))
	if err != nil || len(n) < 11 {
		return ""
	}
	// A UK mobile is always this long: less is the start of one.
	if strings.HasPrefix(n, "+447") && len(n) != 13 {
		return ""
	}
	return n
}

// partOfNumber returns the digits of s if s is little else: people stop for
// breath, or to look, while reading out a number.
func partOfNumber(s string) string {
	d := strings.TrimPrefix(spokenDigits(s), "+")
	other := 0
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.Trim(w, ".,!?-")
		if w != "" && w != "double" && w != "treble" && w != "triple" && spokenDigits(w) == "" {
			other++
		}
	}
	if len(d) < max(other, 1) {
		return ""
	}
	return d
}

// NormaliseNumber puts a phone number in one form: +447700900123 for a public
// number (a leading 0 is read as UK), bare digits for an internal extension.
func NormaliseNumber(s string) (string, error) {
	plus := strings.HasPrefix(strings.TrimSpace(s), "+")
	d := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
	for _, r := range s {
		if !strings.ContainsRune("0123456789+ -().", r) {
			return "", invalid("a phone number can only have digits")
		}
	}
	switch {
	case plus:
	case strings.HasPrefix(d, "00"):
		d, plus = d[2:], true
	case strings.HasPrefix(d, "0") && len(d) >= 10:
		d, plus = "44"+d[1:], true
	case strings.HasPrefix(d, "44") && len(d) >= 11:
		plus = true
	}
	// +44 (0)7700 900123
	if plus && strings.HasPrefix(d, "440") {
		d = "44" + d[3:]
	}
	if plus {
		if len(d) < 10 || len(d) > 15 {
			return "", invalid("that phone number is not the right length")
		}
		return "+" + d, nil
	}
	if len(d) < 2 || len(d) > 6 {
		return "", invalid("that phone number is not the right length")
	}
	return d, nil
}

// sayNumber spaces a number out so it is read digit by digit, in groups.
func sayNumber(n string) string {
	if strings.HasPrefix(n, "+44") {
		n = "0" + n[3:]
	}
	n = strings.TrimPrefix(n, "+")
	var groups []string
	for i := 0; i < len(n); {
		size := 3
		if i == 0 && len(n) > 6 {
			size = 5
		}
		end := min(i+size, len(n))
		groups = append(groups, strings.Join(strings.Split(n[i:end], ""), " "))
		i = end
	}
	return strings.Join(groups, ", ")
}

// sentences splits streamed text into whole sentences as they complete.
type sentences struct{ buf string }

var reAbbrev = regexp.MustCompile(`(?i)(\b(mr|mrs|ms|dr|st|no|approx|e\.g|i\.e)|\b[ap]\.m|\b[a-z])$`)

func (s *sentences) add(chunk string) (out []string) {
	s.buf += chunk
	for {
		cut := -1
		for i := 0; i < len(s.buf)-1; i++ {
			c := s.buf[i]
			if c == '\n' {
				cut = i
				break
			}
			if (c == '.' || c == '!' || c == '?') && (s.buf[i+1] == ' ' || s.buf[i+1] == '\n') {
				if c == '.' && reAbbrev.MatchString(s.buf[:i]) {
					continue
				}
				cut = i
				break
			}
		}
		if cut < 0 {
			return out
		}
		if t := tidy(s.buf[:cut+1]); t != "" {
			out = append(out, t)
		}
		s.buf = s.buf[cut+1:]
	}
}

func (s *sentences) rest() string {
	t := tidy(s.buf)
	s.buf = ""
	return t
}

var reMarkup = regexp.MustCompile("[*_#`\"|<>\\[\\]]+")

// tidy drops markdown and list marks, which would be read aloud.
func tidy(s string) string {
	s = reMarkup.ReplaceAllString(s, "")
	s = strings.TrimLeft(strings.TrimSpace(s), "-• ")
	s = strings.Join(strings.Fields(s), " ")
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
		return ""
	}
	return s
}

var unitWords = map[string]int{
	"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9,
	"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16,
	"seventeen": 17, "eighteen": 18, "nineteen": 19,
}
var tenWords = map[string]int{
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

// numbersIn lists every number in s, in digits, whether written as digits or
// words. "£65.50" is 65.50; "sixty-five" is 65; "half past" is 30.
func numbersIn(s string) []string {
	var out []string
	cur, have := 0, false
	flush := func() {
		if have {
			out = append(out, strconv.Itoa(cur))
		}
		cur, have = 0, false
	}
	s = strings.ToLower(strings.ReplaceAll(s, "half past", "thirty past"))
	s = regexp.MustCompile(`(\d),(\d{3})\b`).ReplaceAllString(s, "$1$2")
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.'
	}) {
		w = strings.Trim(w, ".")
		if u, ok := unitWords[w]; ok {
			if have && (cur%10 != 0 || cur == 0 || u >= 10 && cur%100 != 0) {
				flush()
			}
			cur, have = cur+u, true
			continue
		}
		if t, ok := tenWords[w]; ok {
			if have && cur%100 != 0 {
				flush()
			}
			cur, have = cur+t, true
			continue
		}
		if (w == "hundred" || w == "thousand") && have {
			if w == "hundred" {
				cur *= 100
			} else {
				cur *= 1000
			}
			continue
		}
		if w == "and" && have && cur >= 100 {
			continue
		}
		flush()
		if w != "" && unicode.IsDigit(rune(w[0])) {
			n := strings.TrimRightFunc(w, unicode.IsLetter)
			if strings.Contains(n, ".") {
				n = strings.TrimSuffix(strings.TrimRight(n, "0"), ".")
			}
			out = append(out, n)
		}
	}
	flush()
	return out
}

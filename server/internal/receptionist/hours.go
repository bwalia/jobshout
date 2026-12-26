package receptionist

import (
	"fmt"
	"strings"
	"time"
)

// Period is one stretch of opening hours. Day is ISO: 1 is Monday.
type Period struct {
	Day   int    `json:"day"`
	Open  string `json:"open"`
	Close string `json:"close"`
}

// Hours are a business's opening hours in its own time zone. Empty means not
// given, which is not the same as closed.
type Hours []Period

var dayNames = [...]string{"", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

func minutes(hhmm string) (int, bool) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func (h Hours) validate() error {
	if len(h) > 28 {
		return invalid("too many opening periods")
	}
	for _, p := range h {
		if p.Day < 1 || p.Day > 7 {
			return invalid("opening hours: day must be 1 (Monday) to 7 (Sunday)")
		}
		from, ok1 := minutes(p.Open)
		to, ok2 := minutes(p.Close)
		if !ok1 || !ok2 {
			return invalid("opening hours: times must be HH:MM")
		}
		if to <= from {
			return invalid("opening hours: closing time must be after opening time")
		}
	}
	return nil
}

// OpenAt reports whether t falls inside the hours. t must already be in the
// business's time zone.
func (h Hours) OpenAt(t time.Time) bool {
	day := isoDay(t)
	now := t.Hour()*60 + t.Minute()
	for _, p := range h {
		from, _ := minutes(p.Open)
		to, _ := minutes(p.Close)
		if p.Day == day && now >= from && now < to {
			return true
		}
	}
	return false
}

func clock(hhmm string) string {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return hhmm
	}
	if t.Minute() == 0 {
		return t.Format("3 pm")
	}
	return t.Format("3:04 pm")
}

func isoDay(t time.Time) int {
	if d := int(t.Weekday()); d != 0 {
		return d
	}
	return 7
}

// on is one weekday's hours in words.
func (h Hours) on(day int) string {
	var open []string
	for _, p := range h {
		if p.Day == day {
			open = append(open, "open "+clock(p.Open)+" to "+clock(p.Close))
		}
	}
	if len(open) == 0 {
		return "closed"
	}
	return strings.Join(open, " and ")
}

// EachDay lists every day of the week with its hours, or nothing when no
// hours were given.
func (h Hours) EachDay() []string {
	if len(h) == 0 {
		return nil
	}
	out := make([]string, 0, 7)
	for d := 1; d <= 7; d++ {
		out = append(out, dayNames[d]+": "+h.on(d))
	}
	return out
}

// Describe says the hours the way a person would, joining days that match:
// "Monday to Friday, 9 am to 5:30 pm. Closed Saturday and Sunday."
func (h Hours) Describe() string {
	if len(h) == 0 {
		return ""
	}
	byDay := [8]string{}
	for _, p := range h {
		s := clock(p.Open) + " to " + clock(p.Close)
		if byDay[p.Day] != "" {
			s = byDay[p.Day] + " and " + s
		}
		byDay[p.Day] = s
	}
	var parts, closed []string
	for d := 1; d <= 7; {
		end := d
		for end < 7 && byDay[end+1] == byDay[d] {
			end++
		}
		if byDay[d] == "" {
			closed = append(closed, dayNames[d:end+1]...)
		} else {
			days := dayNames[d]
			if end > d {
				days += " to " + dayNames[end]
			}
			parts = append(parts, fmt.Sprintf("%s, %s", days, byDay[d]))
		}
		d = end + 1
	}
	out := strings.Join(parts, "; ") + "."
	if len(closed) > 0 {
		out += " Closed " + joinAnd(closed) + "."
	}
	return out
}

func joinAnd(v []string) string {
	if len(v) < 2 {
		return strings.Join(v, "")
	}
	return strings.Join(v[:len(v)-1], ", ") + " and " + v[len(v)-1]
}

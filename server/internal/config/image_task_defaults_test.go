package config

import "testing"

func TestParseImageTaskDefaults(t *testing.T) {
	got := parseImageTaskDefaults(" course=claude-art:m1, manual=gemini ,bad, =x:y, chat=")
	if len(got) != 2 || got["course"] != [2]string{"claude-art", "m1"} || got["manual"] != [2]string{"gemini", ""} {
		t.Errorf("got %v", got)
	}
}

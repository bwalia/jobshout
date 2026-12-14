package chatsvc

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTitleFrom(t *testing.T) {
	cases := map[string]string{
		"":          "New chat",
		"  hello  ": "hello",
		"Write a blog post about remote hiring. Make it 800 words and cite sources.":               "Write a blog post about remote hiring",
		"Can you check why the int deploy failed? It said context deadline exceeded.":              "Can you check why the int deploy failed?",
		"# Plan\n\nDraft the launch emails for next week":                                          "Plan Draft the launch emails for next week",
		"Hi. Draft the launch emails for next week":                                                "Hi. Draft the launch emails for next week",
		"Summarise the latest quarterly results for every portfolio company we hold, with a table": "Summarise the latest quarterly results for every portfolio…",
	}
	for in, want := range cases {
		if got := titleFrom(in); got != want {
			t.Errorf("titleFrom(%q) = %q, want %q", in, got, want)
		}
	}
	// Never cut inside a character.
	long := strings.Repeat("é", 100)
	got := titleFrom(long)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != titleMax+1 {
		t.Fatalf("got %q", got)
	}
}

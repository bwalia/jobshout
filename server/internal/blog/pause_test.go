package blog

import (
	"context"
	"errors"
	"testing"
)

// Paused is asked before each brief: true stops the batch there, after the
// article in progress was finished and stored, and says so with ErrPaused.
func TestGenerate_PausedStopsBetweenArticles(t *testing.T) {
	r := newTestRunner(nil, writeScript("Title", "# Title\n\nBody.")...)
	stored := 0
	arts, err := r.Generate(context.Background(), GenerateRequest{
		Briefs:    briefsFor("one", "two", "three"),
		OnArticle: func(GeneratedArticle) error { stored++; return nil },
		Paused:    func() bool { return stored >= 1 },
	}, nil)
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("err = %v, want ErrPaused", err)
	}
	if len(arts) != 1 || stored != 1 || arts[0].Topic != "one" {
		t.Fatalf("got %d articles (%d stored), want only the first", len(arts), stored)
	}
}

// A pause before the first article writes nothing and is still a pause.
func TestGenerate_PausedBeforeFirstArticle(t *testing.T) {
	r := newTestRunner(nil, writeScript("Title", "# Title\n\nBody.")...)
	arts, err := r.Generate(context.Background(), GenerateRequest{
		Briefs: briefsFor("one", "two"),
		Paused: func() bool { return true },
	}, nil)
	if !errors.Is(err, ErrPaused) || len(arts) != 0 {
		t.Fatalf("got %d articles, err %v; want none and ErrPaused", len(arts), err)
	}
}

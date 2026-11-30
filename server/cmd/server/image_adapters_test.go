package main

import (
	"testing"

	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/model"
)

func TestChoiceApplies(t *testing.T) {
	cover := blog.ImageChoice{Provider: "flux", Model: "m"}
	all := blog.ImageChoice{Provider: "flux", Model: "m", Figures: true}
	cases := []struct {
		name   string
		c      blog.ImageChoice
		source string
		want   bool
	}{
		{"cover choice draws the cover", cover, model.ImageSourceBlogCover, true},
		{"cover choice leaves figures alone", cover, model.ImageSourceBlogInline, false},
		{"redraw choice draws figures", all, model.ImageSourceBlogInline, true},
		{"redraw choice draws the cover", all, model.ImageSourceBlogCover, true},
		{"never other callers", all, "task_manager", false},
	}
	for _, tc := range cases {
		if got := choiceApplies(tc.c, tc.source); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

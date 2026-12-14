package repository

import "testing"

func TestMarkdownExcerpt(t *testing.T) {
	md := "# The Title\n\n![cover](x.png)\n\nShort.\n\nHiring in **2026** is [harder than ever](https://example.test) for small teams[^1], and the old playbook of posting and praying no longer works for anyone.\n\n## Next"
	got := markdownExcerpt(md, 80)
	want := "Hiring in 2026 is harder than ever for small teams, and the old playbook of…"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if markdownExcerpt("# Only a heading", 80) != "" {
		t.Fatal("no paragraph, no excerpt")
	}
}

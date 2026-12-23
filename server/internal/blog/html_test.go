package blog

import (
	"strings"
	"testing"
)

func TestRenderHTML(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		want     []string
		notWant  []string
	}{
		{
			name:     "headings and emphasis",
			markdown: "# Title\n\n## Section\n\nSome **bold** and *italic* text.",
			want:     []string{"<h2>Section</h2>", "<strong>bold</strong>", "<em>italic</em>"},
			// The leading H1 is the post title, which the CMS renders itself.
			notWant: []string{"<h1>"},
		},
		{
			name:     "fenced code block keeps its language",
			markdown: "# T\n\n```go\nfmt.Println(\"hi\")\n```",
			want:     []string{"<pre>", "<code class=\"language-go\">", "fmt.Println"},
		},
		{
			name:     "lists",
			markdown: "# T\n\n- one\n- two\n",
			want:     []string{"<ul>", "<li>one</li>", "<li>two</li>"},
		},
		{
			// opsapi refuses a post with an <input> in it.
			name:     "a checklist has no form controls",
			markdown: "# T\n\n- [ ] rotate keys\n- [x] audit access\n\n1. [ ] loose\n\n2. [X] items\n",
			want:     []string{"<li>☐ rotate keys</li>", "<li>☑ audit access</li>", "☐ loose", "☑ items"},
			notWant:  []string{"<input"},
		},
		{
			name:     "an input tag in a code sample stays as written",
			markdown: "# T\n\n```html\n<input disabled=\"\" type=\"checkbox\">\n```",
			want:     []string{"&lt;input disabled=&quot;&quot; type=&quot;checkbox&quot;&gt;"},
			notWant:  []string{"☐"},
		},
		{
			name:     "GFM table",
			markdown: "# T\n\n| a | b |\n|---|---|\n| 1 | 2 |",
			want:     []string{"<table>", "<th>a</th>", "<td>1</td>"},
			notWant:  []string{"|---|"},
		},
		{
			name:     "links",
			markdown: "# T\n\n[docs](https://example.com)",
			want:     []string{`<a href="https://example.com">docs</a>`},
		},
		{
			// The prompt asks for pure markdown; HTML in the output is the model
			// off-script, and this body goes onto a public page.
			name:     "raw HTML is escaped, not passed through",
			markdown: "# T\n\n<script>alert(1)</script>",
			notWant:  []string{"<script>"},
		},
		{
			// Models soft-wrap paragraphs. Those newlines must not become <br>
			// or the article renders with breaks mid-sentence in the CMS.
			name:     "a soft-wrapped paragraph reflows into one paragraph",
			markdown: "# T\n\nA sentence that the model wrapped\nacross two source lines.",
			want:     []string{"<p>A sentence that the model wrapped\nacross two source lines.</p>"},
			notWant:  []string{"<br>"},
		},
		{
			name:     "an H1 further down the body survives",
			markdown: "# Title\n\nIntro.\n\n# Later heading\n\nMore.",
			want:     []string{"<h1>Later heading</h1>"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := renderHTML(tt.markdown)
			if err != nil {
				t.Fatalf("renderHTML: %v", err)
			}
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("output missing %q:\n%s", w, got)
				}
			}
			for _, n := range tt.notWant {
				if strings.Contains(got, n) {
					t.Errorf("output should not contain %q:\n%s", n, got)
				}
			}
		})
	}
}

func TestArticleTitle(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		topic    string
		want     string
	}{
		{"H1 wins", "# Debugging Kubernetes\n\nBody", "k8s debugging", "Debugging Kubernetes"},
		{"topic when there is no H1", "Just prose.", "k8s debugging", "k8s debugging"},
		{"topic when the H1 is empty", "#\n\nBody", "k8s debugging", "k8s debugging"},
		{"H2 is not a title", "## Section\n\nBody", "fallback", "fallback"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := articleTitle(tt.markdown, tt.topic); got != tt.want {
				t.Errorf("articleTitle() = %q, want %q", got, tt.want)
			}
		})
	}
}

// The whole article being one H1 line leaves nothing to render. It must not
// take the stripping logic out of bounds.
func TestStripLeadingH1_DropsUnderlineUnderTheHeading(t *testing.T) {
	cases := map[string]string{
		"# Title\n==========\n\n## Intro\n\nBody": "## Intro\n\nBody",
		"# Title\n  ------  \n\nBody":             "Body",
		"# Title\n\n========\n\nBody":             "Body",
		"# Title\n==========":                     "",
		"# Title\n- a list item\n- another":       "- a list item\n- another",
		"# Title\n=\nBody":                        "=\nBody",
		"# Title\n\nParagraph\n=========\n\nMore": "Paragraph\n=========\n\nMore",
	}
	for in, want := range cases {
		if got := stripLeadingH1(in); got != want {
			t.Errorf("stripLeadingH1(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderHTML_NoStrayUnderlineParagraph(t *testing.T) {
	html, err := renderHTML("# Title\n==============\n\n## Section\n\nText.")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "===") || strings.Contains(html, "<h1") {
		t.Errorf("rendered HTML kept the heading or its underline: %s", html)
	}
	if ex := articleExcerpt(html); strings.HasPrefix(ex, "=") {
		t.Errorf("excerpt starts with the underline: %q", ex)
	}
}

func TestStripLeadingH1_OnlyHeading(t *testing.T) {
	if got := stripLeadingH1("# Just a title"); got != "" {
		t.Errorf("stripLeadingH1() = %q, want empty", got)
	}
}

func TestArticleExcerpt(t *testing.T) {
	t.Run("strips markup and collapses whitespace", func(t *testing.T) {
		got := articleExcerpt("<h2>Heading</h2>\n<p>First <strong>real</strong> sentence.</p>")
		want := "Heading First real sentence."
		if got != want {
			t.Errorf("articleExcerpt() = %q, want %q", got, want)
		}
	})

	t.Run("resolves entities so the excerpt reads as text", func(t *testing.T) {
		got := articleExcerpt("<p>Ops &amp; monitoring</p>")
		if strings.Contains(got, "&amp;") {
			t.Errorf("entity left unresolved: %q", got)
		}
	})

	t.Run("trims on a word boundary", func(t *testing.T) {
		body := "<p>" + strings.Repeat("alpha ", 60) + "</p>"
		got := articleExcerpt(body)
		if len([]rune(got)) > excerptLimit+1 { // +1 for the ellipsis
			t.Errorf("excerpt is %d runes, want at most %d", len([]rune(got)), excerptLimit+1)
		}
		if !strings.HasSuffix(got, "…") {
			t.Errorf("a trimmed excerpt should be marked as such: %q", got)
		}
		if strings.Contains(got, "alph…") {
			t.Errorf("excerpt cut mid-word: %q", got)
		}
	})

	t.Run("empty body", func(t *testing.T) {
		if got := articleExcerpt(""); got != "" {
			t.Errorf("articleExcerpt(\"\") = %q, want empty", got)
		}
	})
}

// goldmark has no idea what mermaid is and renders the fence as a code block,
// which would publish the diagram's source as literal text. The CMS path does
// not run mermaid.js, so we emit a mermaid.ink <img> that paints without it.
func TestRenderHTML_MermaidBecomesAnImage(t *testing.T) {
	md := "# Title\n\nBefore.\n\n```mermaid\nsequenceDiagram\n    A->>B: hi\n```\n\nAfter."

	got, err := renderHTML(md)
	if err != nil {
		t.Fatalf("renderHTML: %v", err)
	}
	if !strings.Contains(got, `<img class="mermaid-diagram"`) {
		t.Errorf("mermaid fence was not converted to an image:\n%s", got)
	}
	if !strings.Contains(got, mermaidInkSVG) {
		t.Errorf("expected a mermaid.ink SVG URL:\n%s", got)
	}
	if strings.Contains(got, `class="language-mermaid"`) {
		t.Errorf("the code block survived:\n%s", got)
	}
	if strings.Contains(got, `<div class="mermaid">`) {
		t.Errorf("legacy mermaid div should not be emitted:\n%s", got)
	}
	// The diagram source is carried in the URL, not as visible page text.
	if strings.Contains(got, "sequenceDiagram") {
		t.Errorf("raw diagram source leaked into the HTML body:\n%s", got)
	}
}

// Only mermaid is rewritten. An article's shell and Go snippets must keep
// rendering as code.
func TestRenderHTML_OtherCodeBlocksAreUntouched(t *testing.T) {
	md := "# T\n\n```go\nfunc main() {}\n```\n\n```bash\nkubectl get pods\n```"

	got, err := renderHTML(md)
	if err != nil {
		t.Fatalf("renderHTML: %v", err)
	}
	for _, want := range []string{`class="language-go"`, `class="language-bash"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %s to survive:\n%s", want, got)
		}
	}
	if strings.Contains(got, `mermaid-diagram`) {
		t.Error("a non-mermaid block was converted")
	}
}

// A label containing a < must not become markup. The source lives in a
// base64 URL segment, so the raw character never appears in the HTML body.
func TestRenderHTML_MermaidAngleBracketSafe(t *testing.T) {
	md := "# T\n\n```mermaid\nflowchart LR\n    A[\"a < b\"] --> B\n```"

	got, err := renderHTML(md)
	if err != nil {
		t.Fatalf("renderHTML: %v", err)
	}
	if strings.Contains(got, `A["a < b"]`) || strings.Contains(got, "a < b") {
		t.Errorf("raw < survived into the markup:\n%s", got)
	}
	if !strings.Contains(got, mermaidInkSVG) {
		t.Errorf("expected a mermaid.ink image:\n%s", got)
	}
}

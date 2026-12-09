package blog

import (
	"context"
	"strings"
	"testing"
)

// The retry prompt carries this; scripted first, it answers only the retry.
const promptPlanRetry = `Your previous reply had no "title"`

// qwen3.8 answered the outline with valid JSON that had no title, and the run
// failed at Planning. A plan with no title is asked for again.
func TestPlan_NoTitleIsAskedForAgain(t *testing.T) {
	r := newTestRunner(nil,
		scriptedResponse{trigger: promptPlanRetry, content: `{"title":"Second Time Lucky","angle":"a","sections":["One"]}`},
		scriptedResponse{trigger: promptPlan, content: `{"angle":"a","sections":["One"]}`},
		scriptedResponse{trigger: promptDraft, content: "# Second Time Lucky\n\nBody [1]."},
		scriptedResponse{trigger: promptReview, content: `{"issues":[]}`},
	)

	arts, err := r.Generate(context.Background(), GenerateRequest{Briefs: briefsFor("observability")}, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if arts[0].Title != "Second Time Lucky" {
		t.Errorf("Title = %q, want the retried plan's title", arts[0].Title)
	}
}

// A plan wrapped one level down is still the plan; no second call is needed.
func TestPlan_NestedPlanIsUnwrapped(t *testing.T) {
	stub := &stubLLM{responses: []scriptedResponse{
		{trigger: promptPlanRetry, content: `{"title":"Wrong One"}`},
		{trigger: promptPlan, content: `{"plan":{"title":"Wrapped Title","angle":"a","sections":["One","Two"]}}`},
	}}
	r := NewRunner(Config{}, stub, nil, nil, testLogger())

	plan, err := r.askPlan(context.Background(), "m", "planning a technical article")
	if err != nil {
		t.Fatalf("askPlan: %v", err)
	}
	if plan.Title != "Wrapped Title" || len(plan.Sections) != 2 {
		t.Errorf("plan = %+v, want the nested plan", plan)
	}
	if len(stub.calls) != 1 {
		t.Errorf("calls = %d, want 1", len(stub.calls))
	}
}

// When the retry has no title either, the error says what the model sent, so
// the next failure on int can be read from the run instead of guessed at.
func TestPlan_NoTitleTwiceQuotesTheReply(t *testing.T) {
	stub := &stubLLM{responses: []scriptedResponse{
		{trigger: "planning", content: `{"headline":"Not a title","sections":["One"]}`},
	}}
	r := NewRunner(Config{}, stub, nil, nil, testLogger())

	_, err := r.askPlan(context.Background(), "m", "planning a technical article")
	if err == nil {
		t.Fatal("askPlan succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "no title") || !strings.Contains(err.Error(), `"headline":"Not a title"`) {
		t.Errorf("err = %v, want it to quote the reply", err)
	}
	if len(stub.calls) != 2 {
		t.Errorf("calls = %d, want 2", len(stub.calls))
	}
}

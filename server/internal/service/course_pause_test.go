package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/course"
	"github.com/jobshout/server/internal/model"
)

// twoChapterGen writes chapter 1, then waits to be cancelled before chapter
// 2 on its first attempt. A resumed attempt writes only what isn't saved.
type twoChapterGen struct {
	mu       sync.Mutex
	attempts []course.State
	wrote1   chan struct{}
}

func (g *twoChapterGen) Ready() error { return nil }

func (g *twoChapterGen) Generate(ctx context.Context, job course.Job, h course.Hooks) error {
	g.mu.Lock()
	g.attempts = append(g.attempts, job.Resume)
	first := len(g.attempts) == 1
	g.mu.Unlock()
	if job.Resume.Outline == nil {
		if err := h.Planned(&model.CourseOutline{Title: "Go", Chapters: []model.CourseOutlineChapter{{Title: "One"}, {Title: "Two"}}}, nil); err != nil {
			return err
		}
	}
	for pos := 1; pos <= 2; pos++ {
		if job.Resume.Done[pos] {
			continue
		}
		if pos == 2 && first {
			close(g.wrote1)
			<-ctx.Done()
			return ctx.Err()
		}
		h.Step(model.CourseStepWriting, "chapter")
		if err := h.Chapter(&model.CourseChapter{Position: pos, Locale: job.Brief.Locale, Title: "Ch"}); err != nil {
			return err
		}
	}
	h.Step(model.CourseStepSaved, "")
	return nil
}

func TestCourseRun_PauseKeepsChaptersAndResumeFinishes(t *testing.T) {
	org := uuid.New()
	agent := courseAgent(org)
	gen := &twoChapterGen{wrote1: make(chan struct{})}
	svc, repo := newCourseSvc(gen, agent)
	ctx := context.Background()

	run, err := svc.CreateRun(ctx, model.CreateCourseRunRequest{AgentID: agent.ID, Brief: model.CourseBrief{Topic: "Go", ChapterCount: 2}}, org, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-gen.wrote1

	if _, err := svc.PauseRun(ctx, run.ID, org); err != nil {
		t.Fatal(err)
	}
	// The attempt unwinds without recording anything over paused.
	time.Sleep(50 * time.Millisecond)
	if got := repo.status(run.ID); got != model.CourseRunPaused {
		t.Fatalf("status after pause = %q", got)
	}
	if ch, _ := repo.ListChapters(ctx, run.ID); len(ch) != 1 {
		t.Fatalf("chapter 1 should be kept: %d", len(ch))
	}
	// Paused is not picked up as an interrupted run.
	if n, _ := svc.ResumeInterrupted(ctx); n != 0 {
		t.Fatalf("resumer took a paused run: %d", n)
	}
	// A second pause is harmless.
	if _, err := svc.PauseRun(ctx, run.ID, org); err != nil {
		t.Fatalf("pause again: %v", err)
	}

	if _, err := svc.ResumeRun(ctx, run.ID, org); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, repo, run.ID, model.CourseRunCompleted)
	if ch, _ := repo.ListChapters(ctx, run.ID); len(ch) != 2 {
		t.Fatalf("chapters after resume = %d", len(ch))
	}
	if repo.upserts[run.ID][1] != 1 {
		t.Fatalf("chapter 1 was written again: %d", repo.upserts[run.ID][1])
	}
	gen.mu.Lock()
	resumed := gen.attempts[1]
	gen.mu.Unlock()
	if resumed.Outline == nil || !resumed.Done[1] {
		t.Fatalf("resume should start from the saved outline and chapter: %+v", resumed)
	}
	got, _ := repo.GetRun(ctx, run.ID)
	if got.Pauses != 1 || got.Attempt != 2 {
		t.Fatalf("pauses=%d attempt=%d", got.Pauses, got.Attempt)
	}

	// Finished: no pause, no resume, each with a reason.
	var refused *agentmodule.RefusedError
	if _, err := svc.PauseRun(ctx, run.ID, org); !errors.As(err, &refused) {
		t.Fatalf("pause of a completed course = %v", err)
	}
	if _, err := svc.ResumeRun(ctx, run.ID, org); !errors.As(err, &refused) {
		t.Fatalf("resume of a completed course = %v", err)
	}
}

func TestCourseRun_StopWhilePausedAndDoubleResume(t *testing.T) {
	org := uuid.New()
	agent := courseAgent(org)
	ctx := context.Background()

	svc, repo := newCourseSvc(&fakeGen{block: true}, agent)
	run, _ := svc.CreateRun(ctx, model.CreateCourseRunRequest{AgentID: agent.ID, Brief: model.CourseBrief{Topic: "Go"}}, org, nil)
	if _, err := svc.PauseRun(ctx, run.ID, org); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelRun(ctx, run.ID, org); err != nil {
		t.Fatalf("stop while paused: %v", err)
	}
	waitStatus(t, repo, run.ID, model.CourseRunCancelled)
	if _, err := svc.ResumeRun(ctx, run.ID, org); err == nil {
		t.Fatal("a stopped course can't resume")
	}

	// Only the first of two resumes starts an attempt.
	run2, _ := svc.CreateRun(ctx, model.CreateCourseRunRequest{AgentID: agent.ID, Brief: model.CourseBrief{Topic: "Go"}}, org, nil)
	_, _ = svc.PauseRun(ctx, run2.ID, org)
	if _, err := svc.ResumeRun(ctx, run2.ID, org); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResumeRun(ctx, run2.ID, org); err == nil {
		t.Fatal("second resume should be refused")
	}
	got, _ := repo.GetRun(ctx, run2.ID)
	if got.Attempt != 2 {
		t.Fatalf("attempt = %d, want 2", got.Attempt)
	}
	_, _ = svc.CancelRun(ctx, run2.ID, org)

	// Another org can't pause it.
	if _, err := svc.PauseRun(ctx, run2.ID, uuid.New()); err == nil {
		t.Fatal("other org paused the run")
	}
}

func TestCourseRun_PausesDontUseUpRestarts(t *testing.T) {
	org := uuid.New()
	agent := courseAgent(org)
	svc, repo := newCourseSvc(&fakeGen{block: true}, agent)
	svc.cfg.MaxResumes = 1
	ctx := context.Background()
	run, _ := svc.CreateRun(ctx, model.CreateCourseRunRequest{AgentID: agent.ID, Brief: model.CourseBrief{Topic: "Go"}}, org, nil)
	for range 3 {
		if _, err := svc.PauseRun(ctx, run.ID, org); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ResumeRun(ctx, run.ID, org); err != nil {
			t.Fatal(err)
		}
	}
	// The server goes away: the run is handed back to be resumed.
	svc.InterruptAll()
	waitStatus(t, repo, run.ID, model.CourseRunResuming)
	svc2 := NewCourseService(repo, &courseAgents{agent: agent}, &fakeGen{block: true}, svc.cfg, nil).(*courseService)
	if n, err := svc2.ResumeInterrupted(ctx); err != nil || n != 1 {
		t.Fatalf("restart after three pauses should still resume: n=%d err=%v status=%s", n, err, repo.status(run.ID))
	}
	svc2.InterruptAll()
}

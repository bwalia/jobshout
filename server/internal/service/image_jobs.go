package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/model"
)

// imageJobSource names the feature that asked for a picture, as the Tasks
// menu shows it.
func imageJobSource(source string) string {
	switch source {
	case "", model.ImageSourceManual:
		return "Images"
	case model.ImageSourceBlogCover:
		return "Article Writer → cover"
	case model.ImageSourceBlogInline:
		return "Article Writer → figure"
	case model.ImageSourceAgentTool:
		return "Agents → generate_image"
	case "chat":
		return "Chat"
	case "course":
		return "Courses"
	case "marketing_email":
		return "Marketing email"
	case "task_manager":
		return "Image Generator agent"
	}
	for _, t := range model.ImageTasks {
		if t.Source == source {
			return t.Label
		}
	}
	return strings.ToUpper(source[:1]) + strings.ReplaceAll(source[1:], "_", " ")
}

func imageJobTitle(prompt string) string {
	p := strings.Join(strings.Fields(prompt), " ")
	if r := []rune(p); len(r) > 80 {
		p = strings.TrimSpace(string(r[:80])) + "…"
	}
	return "Image: " + p
}

// imageStopError is what a generation that did not finish returns and its
// job records, in words rather than "context canceled". ctx is the job's.
func imageStopError(ctx context.Context, err error) error {
	switch {
	case errors.Is(context.Cause(ctx), jobs.ErrStopped):
		return fmt.Errorf("image generation was stopped from the Tasks menu: %w", jobs.ErrStopped)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("image generation took too long and was stopped: %w", err)
	case ctx.Err() != nil:
		return fmt.Errorf("image generation was cancelled: the request that asked for it was closed before the picture was ready: %w", err)
	}
	return err
}

// gpuQueue mirrors, for one process, the workstation's one-picture-at-a-time
// GPU lock: each generation sent to a provider that draws one picture at a
// time joins the line, and its job says how many are ahead until it reaches
// the front. Other replicas' pictures are not seen, so "Drawing" can still
// mean waiting a little on a shared workstation.
type gpuQueue struct {
	mu   sync.Mutex
	line []uuid.UUID
}

// serialProviders draw one picture at a time.
var serialProviders = map[string]bool{imagegen.ProviderMFlux: true}

func (q *gpuQueue) join(id uuid.UUID) (leave func()) {
	q.mu.Lock()
	q.line = append(q.line, id)
	jobs.Message(id, queueMessage(len(q.line)-1))
	q.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			for i, v := range q.line {
				if v == id {
					q.line = append(q.line[:i], q.line[i+1:]...)
					q.announce(i)
					return
				}
			}
		})
	}
}

// ahead is how many pictures are in line before id; -1 when not in line.
func (q *gpuQueue) ahead(id uuid.UUID) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, v := range q.line {
		if v == id {
			return i
		}
	}
	return -1
}

// announce tells the jobs from position from on that they moved up. Caller
// holds mu.
func (q *gpuQueue) announce(from int) {
	for i := from; i < len(q.line); i++ {
		jobs.Message(q.line[i], queueMessage(i))
	}
}

func queueMessage(ahead int) string {
	switch ahead {
	case 0:
		return "Drawing the picture"
	case 1:
		return "Waiting: 1 picture ahead on the image workstation"
	default:
		return fmt.Sprintf("Waiting: %d pictures ahead on the image workstation", ahead)
	}
}

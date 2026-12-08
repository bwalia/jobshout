// Package runcontrol lets a person pause, resume or stop an agent run that is
// already executing. It carries three things on the run's context, so the
// engine interfaces between the service and the agent loop stay unchanged:
//
//   - a Poll the loop calls between iterations ("should I pause or stop?"),
//   - a SaveCheckpoint the loop calls when it pauses, with its serialised state,
//   - the checkpoint to continue from, when the run is being resumed.
//
// A loop that never consults the context (a sidecar engine) simply cannot be
// paused; stopping it still works by cancelling the context.
package runcontrol

import (
	"context"
	"errors"
)

// Signal is a request from a person to a running loop.
type Signal string

const (
	None  Signal = ""
	Pause Signal = "pause"
	Stop  Signal = "stop"
)

// ErrPaused ends a loop that saved a checkpoint and returned because a person
// paused it. The run is not finished: Resume continues from the checkpoint.
var ErrPaused = errors.New("run paused by user")

// ErrStopped ends a loop that a person stopped. Terminal: never retried.
var ErrStopped = errors.New("run stopped by user")

// Hooks are what a controllable run carries on its context.
type Hooks struct {
	// Poll reports the pending request for this run, or None. Called once per
	// loop iteration, so it must be cheap. Nil means never interrupted.
	Poll func(ctx context.Context) Signal
	// SaveCheckpoint stores the loop's serialised state when it pauses.
	SaveCheckpoint func(ctx context.Context, state []byte) error
	// ResumeFrom is the checkpoint to continue from; nil for a fresh run.
	ResumeFrom []byte
}

type hooksKey struct{}

// With returns ctx carrying h.
func With(ctx context.Context, h Hooks) context.Context {
	return context.WithValue(ctx, hooksKey{}, h)
}

func from(ctx context.Context) Hooks {
	h, _ := ctx.Value(hooksKey{}).(Hooks)
	return h
}

// Check returns the pending request for the run on ctx. A cancelled context
// reads as Stop, so a loop exits promptly even between polls.
func Check(ctx context.Context) Signal {
	if ctx.Err() != nil {
		return Stop
	}
	h := from(ctx)
	if h.Poll == nil {
		return None
	}
	return h.Poll(ctx)
}

// CanPause reports whether a pause on this context can be honoured: a
// checkpoint has somewhere to go.
func CanPause(ctx context.Context) bool {
	return from(ctx).SaveCheckpoint != nil
}

// SaveCheckpoint stores state through the run's hook.
func SaveCheckpoint(ctx context.Context, state []byte) error {
	h := from(ctx)
	if h.SaveCheckpoint == nil {
		return errors.New("runcontrol: run has no checkpoint store")
	}
	return h.SaveCheckpoint(ctx, state)
}

// ResumeFrom returns the checkpoint the run continues from, or nil.
func ResumeFrom(ctx context.Context) []byte {
	return from(ctx).ResumeFrom
}

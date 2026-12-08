package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/linuxpatch"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/secretsrot"
	"github.com/jobshout/server/internal/tools"
)

var (
	ErrLinuxPatchRunNotFound    = errors.New("linux patch run not found")
	ErrLinuxPatchNotCancellable = errors.New("linux patch run cannot be cancelled")
)

// LinuxPatchService is the launch and HTTP surface.
type LinuxPatchService interface {
	CreateRun(ctx context.Context, req model.CreateLinuxPatchRunRequest, orgID uuid.UUID, requestedBy *uuid.UUID) (*model.LinuxPatchRun, error)
	GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
	ListRuns(ctx context.Context, orgID uuid.UUID, pagination model.PaginationParams) (*model.PaginatedResponse[model.LinuxPatchRun], error)
	CancelRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
	// PauseRun asks a rolling patch to stop before its next server; an
	// upgrade or reboot in progress always finishes first.
	PauseRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
	// ResumeRun continues a paused roll from the next unpatched server.
	ResumeRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
	Status(ctx context.Context) map[string]any
}

type linuxPatchService struct {
	repo      repository.LinuxPatchRunRepository
	agentRepo repository.AgentRepository
	cfg       linuxpatch.Config
	vaultCfg  secretsrot.Config
	llm       llm.Client
	logger    *zap.Logger
	mu        sync.Mutex
	cancels   map[uuid.UUID]context.CancelFunc
	// pauses are pause requests for runs executing on this replica; other
	// replicas' requests reach the loop through the run row.
	pauses map[uuid.UUID]bool
	// patchHost replaces the SSH step per server (tests); nil is real SSH.
	patchHost func(ctx context.Context, h linuxpatch.HostTarget, idx, total int) model.LinuxPatchHostResult
}

// NewLinuxPatchService wires SSH + optional Vault + LLM.
func NewLinuxPatchService(
	repo repository.LinuxPatchRunRepository,
	agentRepo repository.AgentRepository,
	cfg linuxpatch.Config,
	vaultCfg secretsrot.Config,
	llmClient llm.Client,
	logger *zap.Logger,
) LinuxPatchService {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &linuxPatchService{
		repo: repo, agentRepo: agentRepo, cfg: cfg, vaultCfg: vaultCfg, llm: llmClient, logger: logger,
		cancels: make(map[uuid.UUID]context.CancelFunc),
		pauses:  make(map[uuid.UUID]bool),
	}
}

func (s *linuxPatchService) Status(ctx context.Context) map[string]any {
	_ = ctx
	return map[string]any{
		"ssh_auth_configured": s.cfg.HasAuth(),
		"vault_configured":    s.vaultCfg.Enabled(),
		"vault_addr":          s.vaultCfg.Addr,
		"llm_configured":      s.llm != nil,
		"ui_login_url":        secretsrot.DefaultUILoginURL,
		"docs_url":            linuxpatch.WSLVaultDocs,
		"message": func() string {
			switch {
			case s.cfg.HasAuth() && s.vaultCfg.Enabled():
				return "SSH env + Vault ready — workflows can chain Secrets Rotation → Linux Patch"
			case s.vaultCfg.Enabled():
				return "Vault ready — set vault_path on runs to fetch SSH keys"
			case s.cfg.HasAuth():
				return "SSH env auth ready"
			default:
				return "Set LINUX_PATCH_SSH_KEY or vault_path + SECRETS_VAULT_TOKEN"
			}
		}(),
	}
}

func (s *linuxPatchService) CreateRun(ctx context.Context, req model.CreateLinuxPatchRunRequest, orgID uuid.UUID, requestedBy *uuid.UUID) (*model.LinuxPatchRun, error) {
	agent, err := s.agentRepo.FindByID(ctx, req.AgentID)
	if err != nil {
		return nil, fmt.Errorf("failed to get agent: %w", err)
	}
	if agent == nil || agent.OrgID != orgID {
		return nil, fmt.Errorf("agent not found")
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "plan"
	}
	workload := strings.TrimSpace(req.Workload)
	if workload == "" {
		workload = "generic"
	}
	reboot := strings.TrimSpace(req.RebootPolicy)
	if reboot == "" {
		reboot = "if_needed"
	}
	var instruction *string
	if strings.TrimSpace(req.Instruction) != "" {
		i := strings.TrimSpace(req.Instruction)
		instruction = &i
	}
	var schedule *string
	if strings.TrimSpace(req.ScheduleAfter) != "" {
		sc := strings.TrimSpace(req.ScheduleAfter)
		schedule = &sc
	}
	now := time.Now()
	run := &model.LinuxPatchRun{
		ID: uuid.New(), AgentID: req.AgentID, TaskID: req.TaskID, OrgID: orgID,
		Status: "queued", Mode: mode, Workload: workload, Hosts: strings.TrimSpace(req.Hosts),
		SSHUser: strings.TrimSpace(req.SSHUser), PreScript: req.PreScript, PostScript: req.PostScript,
		Services: strings.TrimSpace(req.Services), RebootPolicy: reboot, DryRun: req.DryRun, UseLLM: req.UseLLM,
		ScheduleAfter: schedule, VaultMount: strings.TrimSpace(req.VaultMount), VaultPath: strings.TrimSpace(req.VaultPath),
		VaultKeyField: strings.TrimSpace(req.VaultKeyField), Instruction: instruction, RequestedBy: requestedBy,
		StartedAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.Create(ctx, run); err != nil {
		return nil, err
	}
	s.start(run, false)
	return run, nil
}

// start executes run in the background; resume continues a paused roll.
func (s *linuxPatchService) start(run *model.LinuxPatchRun, resume bool) {
	runCtx, cancel := context.WithCancel(tools.WithOrg(context.Background(), run.OrgID))
	s.mu.Lock()
	s.cancels[run.ID] = cancel
	s.mu.Unlock()
	go func() {
		defer cancel()
		// Its task's heartbeat: if this process dies mid-roll, the run is
		// failed (AbandonRun) rather than left "running".
		defer jobs.LiveRun(model.BuiltinLinuxPatch, run.ID)()
		s.execute(runCtx, run, resume)
	}()
}

// AbandonRun fails a run left executing by a server that went away. A
// paused or finished run is left alone.
func (s *linuxPatchService) AbandonRun(ctx context.Context, runID, orgID uuid.UUID, reason string) error {
	run, err := s.GetRun(ctx, runID, orgID)
	if err != nil {
		return err
	}
	if run.Status != "queued" && run.Status != "running" {
		return nil
	}
	now := time.Now()
	run.Status = "failed"
	run.CompletedAt = &now
	run.ErrorMessage = &reason
	_, err = s.repo.UpdateIfStatus(ctx, run, "queued", "running")
	return err
}

// save writes run while it is still queued or running. False means it was
// stopped meanwhile (possibly by another replica) and was not written over.
func (s *linuxPatchService) save(run *model.LinuxPatchRun) bool {
	ok, err := s.repo.UpdateIfStatus(context.Background(), run, "queued", "running")
	if err != nil {
		s.logger.Warn("linux patch: save run", zap.String("run_id", run.ID.String()), zap.Error(err))
		return true
	}
	return ok
}

// checkpoint runs before each server of a roll: stop if cancelled here or
// on another replica, pause if asked here or on another replica.
func (s *linuxPatchService) checkpoint(ctx context.Context, id uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if cur, err := s.repo.GetByID(ctx, id); err == nil && cur != nil && cur.Status == "cancelled" {
		return context.Canceled
	}
	s.mu.Lock()
	local := s.pauses[id]
	s.mu.Unlock()
	if local {
		return linuxpatch.ErrPaused
	}
	requested, err := s.repo.PauseRequested(ctx, id)
	if err != nil {
		s.logger.Debug("linux patch: read pause request", zap.String("run_id", id.String()), zap.Error(err))
		return nil
	}
	if requested {
		return linuxpatch.ErrPaused
	}
	return nil
}

func (s *linuxPatchService) execute(ctx context.Context, run *model.LinuxPatchRun, resume bool) {
	defer func() {
		s.mu.Lock()
		delete(s.cancels, run.ID)
		delete(s.pauses, run.ID)
		s.mu.Unlock()
	}()
	if !resume {
		run.Status = "running"
		if !s.save(run) {
			return // stopped before it started
		}
	}

	opt := linuxpatch.RunOptions{
		Mode: run.Mode, Workload: run.Workload, HostsRaw: run.Hosts, SSHUser: run.SSHUser,
		PreScript: run.PreScript, PostScript: run.PostScript, Services: linuxpatch.ParseServices(run.Services),
		RebootPolicy: run.RebootPolicy, DryRun: run.DryRun, UseLLM: run.UseLLM,
		VaultMount: run.VaultMount, VaultPath: run.VaultPath, VaultKeyField: run.VaultKeyField,
		VaultCfg:   s.vaultCfg,
		BeforeHost: func(int, int) error { return s.checkpoint(ctx, run.ID) },
		PatchHost:  s.patchHost,
	}
	if resume {
		opt.Resume = &linuxpatch.ResumeState{Phases: run.Phases, Plan: run.Plan, Done: run.HostResults}
	}
	if run.Instruction != nil {
		opt.Instruction = *run.Instruction
	}
	var llmClient llm.Client
	if run.UseLLM {
		llmClient = s.llm
	}
	outcome, err := linuxpatch.Execute(ctx, s.cfg, llmClient, opt, func(p model.LinuxPatchPhase) {
		found := false
		for i := range run.Phases {
			if run.Phases[i].Key == p.Key {
				run.Phases[i] = p
				found = true
				break
			}
		}
		if !found {
			run.Phases = append(run.Phases, p)
		}
		_ = s.save(run)
	})
	if outcome != nil {
		run.Phases = outcome.Phases
		run.HostResults = outcome.HostResults
		plan := outcome.Plan
		run.Plan = &plan
	}
	now := time.Now()
	paused := errors.Is(err, linuxpatch.ErrPaused)
	switch {
	case paused:
		run.Status = "paused"
		run.ErrorMessage = nil
		run.CompletedAt = nil
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		run.Status = "cancelled"
		msg := "cancelled"
		run.ErrorMessage = &msg
		run.CompletedAt = &now
	case err != nil:
		msg := err.Error()
		run.ErrorMessage = &msg
		run.Status = "failed"
		run.CompletedAt = &now
	default:
		run.Status = "completed"
		run.CompletedAt = &now
	}
	if paused {
		// Cleared before the run reads paused, so a resume never sees a
		// stale request and pauses again at once.
		if err := s.repo.SetPauseRequested(context.Background(), run.ID, false); err != nil {
			s.logger.Debug("linux patch: clear pause request", zap.String("run_id", run.ID.String()), zap.Error(err))
		}
	}
	if !s.save(run) {
		s.keepStop(run)
	}
}

// keepStop records the work done so far on a run that was stopped while
// its loop was finishing, keeping the stop.
func (s *linuxPatchService) keepStop(run *model.LinuxPatchRun) {
	cur, err := s.repo.GetByID(context.Background(), run.ID)
	if err != nil || cur == nil || cur.Status != "cancelled" {
		return
	}
	run.Status = cur.Status
	run.ErrorMessage = cur.ErrorMessage
	run.CompletedAt = cur.CompletedAt
	if _, err := s.repo.UpdateIfStatus(context.Background(), run, "cancelled"); err != nil {
		s.logger.Warn("linux patch: save stopped run", zap.String("run_id", run.ID.String()), zap.Error(err))
	}
}

func (s *linuxPatchService) GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error) {
	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.OrgID != orgID {
		return nil, ErrLinuxPatchRunNotFound
	}
	return run, nil
}

func (s *linuxPatchService) ListRuns(ctx context.Context, orgID uuid.UUID, pagination model.PaginationParams) (*model.PaginatedResponse[model.LinuxPatchRun], error) {
	pagination.Normalize()
	return s.repo.ListByOrg(ctx, orgID, pagination)
}

func (s *linuxPatchService) CancelRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error) {
	run, err := s.GetRun(ctx, runID, orgID)
	if err != nil {
		return nil, err
	}
	switch run.Status {
	case "cancelled":
		return run, nil
	case "completed", "failed":
		return nil, ErrLinuxPatchNotCancellable
	}
	now := time.Now()
	run.Status = "cancelled"
	run.CompletedAt = &now
	msg := "cancelled by operator"
	run.ErrorMessage = &msg
	// Record the stop first, so a loop finishing now can't write over it
	// (it keeps the stop and adds its results).
	ok, err := s.repo.UpdateIfStatus(ctx, run, "queued", "running", "paused")
	if err != nil {
		return nil, err
	}
	if !ok {
		cur, err := s.GetRun(ctx, runID, orgID)
		if err != nil {
			return nil, err
		}
		if cur.Status == "cancelled" {
			return cur, nil
		}
		return nil, ErrLinuxPatchNotCancellable
	}
	s.mu.Lock()
	if cancel, ok := s.cancels[runID]; ok {
		cancel()
	}
	delete(s.pauses, runID)
	s.mu.Unlock()
	return run, nil
}

func (s *linuxPatchService) PauseRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error) {
	run, err := s.GetRun(ctx, runID, orgID)
	if err != nil {
		return nil, err
	}
	switch run.Status {
	case "paused":
		return run, nil
	case "queued", "running":
	default:
		return nil, agentmodule.Refuse("This patch run has already finished, so it can't be paused.")
	}
	if why := linuxpatch.PauseRefusal(run.Mode, run.Hosts); why != "" {
		return nil, agentmodule.Refuse(why)
	}
	s.mu.Lock()
	_, local := s.cancels[runID]
	if local {
		s.pauses[runID] = true
	}
	s.mu.Unlock()
	// Persisted too, for a loop running on another replica.
	if err := s.repo.SetPauseRequested(ctx, runID, true); err != nil {
		if !local {
			return nil, err
		}
		s.logger.Warn("linux patch: persist pause request", zap.String("run_id", runID.String()), zap.Error(err))
	}
	return run, nil
}

func (s *linuxPatchService) ResumeRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error) {
	run, err := s.GetRun(ctx, runID, orgID)
	if err != nil {
		return nil, err
	}
	switch run.Status {
	case "paused":
	case "queued", "running":
		// Still on its current server: take back the pause it hasn't reached.
		s.mu.Lock()
		delete(s.pauses, runID)
		s.mu.Unlock()
		if err := s.repo.SetPauseRequested(ctx, runID, false); err != nil {
			return nil, err
		}
		return run, nil
	default:
		return nil, agentmodule.Refuse("Only a paused patch run can be resumed.")
	}
	if err := s.repo.SetPauseRequested(ctx, runID, false); err != nil {
		s.logger.Warn("linux patch: clear pause request", zap.String("run_id", runID.String()), zap.Error(err))
	}
	run.Status = "running"
	run.ErrorMessage = nil
	run.CompletedAt = nil
	ok, err := s.repo.UpdateIfStatus(ctx, run, "paused")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, agentmodule.Refuse("This patch run is no longer paused.")
	}
	s.start(run, true)
	return run, nil
}

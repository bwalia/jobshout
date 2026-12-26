package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/mcp"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/secretbox"
)

// ErrMCPCredentialNeeded refuses to send a saved credential to a new address:
// whoever edits a server could otherwise collect it on a host of their own.
var ErrMCPCredentialNeeded = errors.New("enter auth_header again to change the server's address (or send it empty to remove it)")

// ErrMCPCredentialInvalid refuses a value that looks already encrypted: it
// would be stored as it is, and never be readable.
var ErrMCPCredentialInvalid = errors.New("the address or auth_header is not valid: it starts like an encrypted value")

type MCPService interface {
	Create(ctx context.Context, orgID, createdBy uuid.UUID, req model.CreateMCPServerRequest) (*model.MCPServer, error)
	Get(ctx context.Context, id uuid.UUID) (*model.MCPServer, error)
	List(ctx context.Context, orgID uuid.UUID) ([]model.MCPServer, error)
	Update(ctx context.Context, id uuid.UUID, req model.UpdateMCPServerRequest) (*model.MCPServer, error)
	Delete(ctx context.Context, id uuid.UUID) error
	ListTools(ctx context.Context, id uuid.UUID) ([]mcp.Tool, error)
}

type mcpService struct {
	repo   repository.MCPRepository
	logger *zap.Logger
	// sealsSecrets is whether the repository encrypts credentials at rest.
	// Without it, new ones are refused, as for integrations.
	sealsSecrets bool
}

func NewMCPService(repo repository.MCPRepository, logger *zap.Logger, sealsSecrets bool) MCPService {
	return &mcpService{repo: repo, logger: logger, sealsSecrets: sealsSecrets}
}

// checkNew says whether a newly entered address and credential can be stored.
func (s *mcpService) checkNew(address, credential string) error {
	if secretbox.IsSealed(address) || secretbox.IsSealed(credential) {
		return ErrMCPCredentialInvalid
	}
	if !s.sealsSecrets && (credential != "" || mcp.AddressHasSecret(address)) {
		return ErrSecretsNotSealed
	}
	return nil
}

func (s *mcpService) Create(ctx context.Context, orgID, createdBy uuid.UUID, req model.CreateMCPServerRequest) (*model.MCPServer, error) {
	if err := s.checkNew(req.URL, req.AuthHeader); err != nil {
		return nil, err
	}
	transport := req.Transport
	if transport == "" {
		transport = model.MCPTransportHTTP
	}
	m := &model.MCPServer{
		OrgID:      orgID,
		Name:       req.Name,
		Transport:  transport,
		URL:        req.URL,
		AuthHeader: req.AuthHeader,
		Enabled:    true,
		CreatedBy:  &createdBy,
	}
	if err := s.repo.Create(ctx, m); err != nil {
		return nil, fmt.Errorf("create mcp server: %w", err)
	}
	return m, nil
}

func (s *mcpService) Get(ctx context.Context, id uuid.UUID) (*model.MCPServer, error) {
	m, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, fmt.Errorf("mcp server not found")
	}
	return m, nil
}

func (s *mcpService) List(ctx context.Context, orgID uuid.UUID) ([]model.MCPServer, error) {
	return s.repo.ListByOrg(ctx, orgID)
}

func (s *mcpService) Update(ctx context.Context, id uuid.UUID, req model.UpdateMCPServerRequest) (*model.MCPServer, error) {
	m, err := s.repo.FindByID(ctx, id)
	if err != nil || m == nil {
		return nil, fmt.Errorf("mcp server not found")
	}

	if req.Name != nil {
		m.Name = *req.Name
	}
	// The address as the API shows it, sent back unchanged, is not a new address.
	if req.URL != nil && *req.URL != m.PublicURL() {
		if m.AuthHeader != "" && req.AuthHeader == nil && !sameOrigin(m.URL, *req.URL) {
			return nil, ErrMCPCredentialNeeded
		}
		if err := s.checkNew(*req.URL, ""); err != nil {
			return nil, err
		}
		m.URL = *req.URL
	}
	if req.AuthHeader != nil {
		if err := s.checkNew("", *req.AuthHeader); err != nil {
			return nil, err
		}
		m.AuthHeader = *req.AuthHeader
	}
	if req.Enabled != nil {
		m.Enabled = *req.Enabled
	}

	if err := s.repo.Update(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

func sameOrigin(a, b string) bool {
	x, errX := url.Parse(a)
	y, errY := url.Parse(b)
	return errX == nil && errY == nil && x.Host != "" &&
		strings.EqualFold(x.Scheme, y.Scheme) && strings.EqualFold(x.Host, y.Host)
}

func (s *mcpService) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.Delete(ctx, id)
}

func (s *mcpService) ListTools(ctx context.Context, id uuid.UUID) ([]mcp.Tool, error) {
	m, err := s.repo.FindByID(ctx, id)
	if err != nil || m == nil {
		return nil, fmt.Errorf("mcp server not found")
	}

	client := mcp.NewClient(m.URL, m.AuthHeader)
	if err := client.Initialize(ctx); err != nil {
		return nil, fmt.Errorf("initialize mcp server %q: %w", m.Name, err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tools from %q: %w", m.Name, err)
	}
	return tools, nil
}

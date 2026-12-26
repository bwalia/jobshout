package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/secretbox"
)

type MCPRepository interface {
	Create(ctx context.Context, m *model.MCPServer) error
	FindByID(ctx context.Context, id uuid.UUID) (*model.MCPServer, error)
	ListByOrg(ctx context.Context, orgID uuid.UUID) ([]model.MCPServer, error)
	Update(ctx context.Context, m *model.MCPServer) error
	Delete(ctx context.Context, id uuid.UUID) error
	// SealExisting encrypts credentials saved in plaintext and returns how
	// many servers it changed. Safe to repeat, and on several replicas at once.
	SealExisting(ctx context.Context) (int, error)
}

type mcpRepository struct {
	pool *pgxpool.Pool
	// box seals the credential, and an address that may hold one, at rest, as
	// for integrations. nil = plaintext; plaintext rows stay readable.
	box *secretbox.Box
}

func NewMCPRepository(pool *pgxpool.Pool, box *secretbox.Box) MCPRepository {
	return &mcpRepository{pool: pool, box: box}
}

// seal returns the address and credential as they are stored.
func (r *mcpRepository) seal(m *model.MCPServer) (address, credential string, err error) {
	address = m.URL
	if address != m.PublicURL() { // more than a host: it may hold a key
		if address, err = r.box.Seal(address); err != nil {
			return "", "", fmt.Errorf("mcp_repo: seal address: %w", err)
		}
	}
	if credential, err = r.box.Seal(m.AuthHeader); err != nil {
		return "", "", fmt.Errorf("mcp_repo: seal credential: %w", err)
	}
	return address, credential, nil
}

// open decrypts in place. A value this server cannot open (no or another
// SECRETS_ENCRYPTION_KEY) stays sealed, so that an edit writes it back instead
// of erasing it; mcp.Client refuses to send it.
func (r *mcpRepository) open(m *model.MCPServer) {
	if plain, err := r.box.Open(m.URL); err == nil {
		m.URL = plain
	}
	if plain, err := r.box.Open(m.AuthHeader); err == nil {
		m.AuthHeader = plain
	}
}

func (r *mcpRepository) SealExisting(ctx context.Context) (int, error) {
	if !r.box.Enabled() {
		return 0, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, url, COALESCE(auth_header, '') FROM mcp_servers
		WHERE url NOT LIKE $1 OR auth_header NOT LIKE $1`, secretbox.Prefix+"%")
	if err != nil {
		return 0, err
	}
	old, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (m model.MCPServer, err error) {
		err = row.Scan(&m.ID, &m.URL, &m.AuthHeader)
		return m, err
	})
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, m := range old {
		address, credential, err := r.seal(&m)
		if err != nil {
			return changed, err
		}
		if address == m.URL && credential == m.AuthHeader {
			continue
		}
		// Only if nobody edited the server in the meantime.
		tag, err := r.pool.Exec(ctx, `
			UPDATE mcp_servers SET url=$1, auth_header=$2
			WHERE id=$3 AND url=$4 AND COALESCE(auth_header, '')=$5`,
			address, nullableString(credential), m.ID, m.URL, m.AuthHeader)
		if err != nil {
			return changed, err
		}
		changed += int(tag.RowsAffected())
	}
	return changed, nil
}

func (r *mcpRepository) Create(ctx context.Context, m *model.MCPServer) error {
	m.ID = uuid.New()
	m.CreatedAt = time.Now()
	m.UpdatedAt = m.CreatedAt
	if m.Transport == "" {
		m.Transport = model.MCPTransportHTTP
	}
	address, credential, err := r.seal(m)
	if err != nil {
		return err
	}

	_, err = r.pool.Exec(ctx, `
		INSERT INTO mcp_servers (id, org_id, name, transport, url, auth_header, enabled, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		m.ID, m.OrgID, m.Name, m.Transport, address, nullableString(credential), m.Enabled, m.CreatedBy, m.CreatedAt, m.UpdatedAt,
	)
	return err
}

func (r *mcpRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.MCPServer, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, org_id, name, transport, url, auth_header, enabled, created_by, created_at, updated_at
		FROM mcp_servers WHERE id = $1`, id)
	return r.scan(row)
}

func (r *mcpRepository) ListByOrg(ctx context.Context, orgID uuid.UUID) ([]model.MCPServer, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, org_id, name, transport, url, auth_header, enabled, created_by, created_at, updated_at
		FROM mcp_servers WHERE org_id = $1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []model.MCPServer
	for rows.Next() {
		m, err := r.scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *m)
	}
	return items, rows.Err()
}

func (r *mcpRepository) Update(ctx context.Context, m *model.MCPServer) error {
	address, credential, err := r.seal(m)
	if err != nil {
		return err
	}
	m.UpdatedAt = time.Now()
	_, err = r.pool.Exec(ctx, `
		UPDATE mcp_servers SET name=$1, url=$2, auth_header=$3, enabled=$4, updated_at=$5
		WHERE id=$6`,
		m.Name, address, nullableString(credential), m.Enabled, m.UpdatedAt, m.ID,
	)
	return err
}

func (r *mcpRepository) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM mcp_servers WHERE id = $1`, id)
	return err
}

func (r *mcpRepository) scan(s scannable) (*model.MCPServer, error) {
	var m model.MCPServer
	var authHeader *string

	err := s.Scan(&m.ID, &m.OrgID, &m.Name, &m.Transport, &m.URL, &authHeader, &m.Enabled, &m.CreatedBy, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if authHeader != nil {
		m.AuthHeader = *authHeader
	}
	r.open(&m)
	return &m, nil
}

// nullableString maps an empty string to a SQL NULL so the nullable auth_header
// column stays NULL rather than an empty string when no header is configured.
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

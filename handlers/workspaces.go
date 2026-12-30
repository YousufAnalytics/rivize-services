package handlers

import (
	"context"
	"regexp"
	"strings"

	"github.com/YousufAnalytics/revise-api/db"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

type EnterWorkspaceRequest struct {
	AgencyName string `json:"agencyName"`
	ClientName string `json:"clientName"`
}

type AgencyDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type ClientSummaryDTO struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ContactName    string `json:"contactName"`
	ContactEmail   string `json:"contactEmail"`
	IncludedRounds int    `json:"includedRounds"`
	AssetCount     int    `json:"assetCount"`
	ApprovedCount  int    `json:"approvedCount"`
}

type WorkspaceSummaryDTO struct {
	Agency       AgencyDTO          `json:"agency"`
	ActiveClient string             `json:"activeClient,omitempty"`
	Clients      []ClientSummaryDTO `json:"clients"`
	Counts       map[string]int     `json:"counts"`
}

var nonAlphanumericRegex = regexp.MustCompile(`[^a-z0-9]+`)

func toSlug(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	s = nonAlphanumericRegex.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func slugToDisplayName(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

// POST /api/workspaces/enter
func EnterWorkspace(c *fiber.Ctx) error {
	ctx := context.Background()

	var req EnterWorkspaceRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid JSON body"})
	}

	agencyName := strings.TrimSpace(req.AgencyName)
	if agencyName == "" {
		return c.Status(400).JSON(fiber.Map{"error": "agencyName is required"})
	}

	slug := toSlug(agencyName)
	if slug == "" {
		return c.Status(400).JSON(fiber.Map{"error": "agencyName must contain valid characters"})
	}

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	defer tx.Rollback(ctx)

	// 1. Find or create agency
	var agency AgencyDTO
	err = tx.QueryRow(ctx, `
		SELECT id, name, slug FROM agencies WHERE slug = $1
	`, slug).Scan(&agency.ID, &agency.Name, &agency.Slug)

	if err == pgx.ErrNoRows {
		err = tx.QueryRow(ctx, `
			INSERT INTO agencies (name, slug)
			VALUES ($1, $2)
			RETURNING id, name, slug
		`, agencyName, slug).Scan(&agency.ID, &agency.Name, &agency.Slug)
	}
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	// 2. If initial clientName is provided, find or create it under this agency
	activeClient := strings.TrimSpace(req.ClientName)
	if activeClient != "" {
		var existingClientID string
		err = tx.QueryRow(ctx, `
			SELECT id FROM clients
			WHERE agency_id = $1 AND LOWER(name) = LOWER($2)
			LIMIT 1
		`, agency.ID, activeClient).Scan(&existingClientID)

		if err == pgx.ErrNoRows {
			email := strings.ToLower(strings.ReplaceAll(activeClient, " ", ".")) + "@clientbrand.com"
			_, err = tx.Exec(ctx, `
				INSERT INTO clients (agency_id, name, contact_name, contact_email, included_rounds)
				VALUES ($1, $2, $2, $3, 3)
			`, agency.ID, activeClient, email)
		}
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	// 3. Load all clients & asset status counts for this workspace
	clients, counts, err := loadWorkspaceClientsAndCounts(ctx, agency.ID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(200).JSON(WorkspaceSummaryDTO{
		Agency:       agency,
		ActiveClient: activeClient,
		Clients:      clients,
		Counts:       counts,
	})
}

// GET /api/agencies/:slug
func GetAgencyWorkspace(c *fiber.Ctx) error {
	ctx := context.Background()
	slug := toSlug(c.Params("slug"))
	if slug == "" {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid agency slug"})
	}

	var agency AgencyDTO
	err := db.Pool.QueryRow(ctx, `
		SELECT id, name, slug FROM agencies WHERE slug = $1
	`, slug).Scan(&agency.ID, &agency.Name, &agency.Slug)

	if err == pgx.ErrNoRows {
		// Auto-provision if navigating directly to a new workspace URL
		err = db.Pool.QueryRow(ctx, `
			INSERT INTO agencies (name, slug)
			VALUES ($1, $2)
			RETURNING id, name, slug
		`, slugToDisplayName(slug), slug).Scan(&agency.ID, &agency.Name, &agency.Slug)
	}
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	clients, counts, err := loadWorkspaceClientsAndCounts(ctx, agency.ID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(WorkspaceSummaryDTO{
		Agency:  agency,
		Clients: clients,
		Counts:  counts,
	})
}

func loadWorkspaceClientsAndCounts(ctx context.Context, agencyID string) ([]ClientSummaryDTO, map[string]int, error) {
	rows, err := db.Pool.Query(ctx, `
		SELECT
			c.id,
			c.name,
			c.contact_name,
			c.contact_email,
			c.included_rounds,
			COUNT(d.id)::int AS asset_count,
			COUNT(d.id) FILTER (WHERE d.status = 'Approved')::int AS approved_count
		FROM clients c
		LEFT JOIN deliverables d ON d.client_id = c.id
		WHERE c.agency_id = $1
		GROUP BY c.id
		ORDER BY c.created_at ASC
	`, agencyID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	clients := make([]ClientSummaryDTO, 0)
	for rows.Next() {
		var cs ClientSummaryDTO
		if err := rows.Scan(
			&cs.ID, &cs.Name, &cs.ContactName, &cs.ContactEmail,
			&cs.IncludedRounds, &cs.AssetCount, &cs.ApprovedCount,
		); err != nil {
			return nil, nil, err
		}
		clients = append(clients, cs)
	}

	counts := map[string]int{
		"all":               0,
		"In Review":         0,
		"Changes Requested": 0,
		"Approved":          0,
	}

	cRows, err := db.Pool.Query(ctx, `
		SELECT status, COUNT(*)::int
		FROM deliverables
		WHERE agency_id = $1
		GROUP BY status
	`, agencyID)
	if err != nil {
		return nil, nil, err
	}
	defer cRows.Close()

	for cRows.Next() {
		var status string
		var cnt int
		if err := cRows.Scan(&status, &cnt); err != nil {
			return nil, nil, err
		}
		counts[status] = cnt
		counts["all"] += cnt
	}

	return clients, counts, nil
}

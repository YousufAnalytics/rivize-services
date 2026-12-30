package handlers

import (
	"context"
	"strings"

	"github.com/YousufAnalytics/revise-api/models"
	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ClientHandler struct {
	DB *pgxpool.Pool
}

func (h *ClientHandler) CreateClient(c *fiber.Ctx) error {
	agencySlug := strings.TrimSpace(c.Params("agencySlug"))
	if agencySlug == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Agency slug is required",
		})
	}

	var req models.CreateClientRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	// Clean & validate
	req.Name = strings.TrimSpace(req.Name)
	req.ContactName = strings.TrimSpace(req.ContactName)
	req.ContactEmail = strings.TrimSpace(req.ContactEmail)

	if req.Name == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Client name is required",
		})
	}
	if req.ContactName == "" {
		req.ContactName = "Client Stakeholder"
	}
	if req.IncludedRounds <= 0 {
		req.IncludedRounds = 3
	}

	ctx := context.Background()

	// 1. Resolve agency_id from agencySlug
	var agencyID string
	err := h.DB.QueryRow(ctx,
		`SELECT id FROM agencies WHERE slug = $1`,
		agencySlug,
	).Scan(&agencyID)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Agency workspace not found",
		})
	}

	// 2. Insert client into DB
	var client models.Client
	err = h.DB.QueryRow(ctx,
		`INSERT INTO clients (agency_id, name, contact_name, contact_email, included_rounds)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id, agency_id, name, contact_name, contact_email, included_rounds, created_at`,
		agencyID,
		req.Name,
		req.ContactName,
		req.ContactEmail,
		req.IncludedRounds,
	).Scan(
		&client.ID,
		&client.AgencyID,
		&client.Name,
		&client.ContactName,
		&client.ContactEmail,
		&client.IncludedRounds,
		&client.CreatedAt,
	)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Could not create client",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(client)
}

func (h *ClientHandler) GetClients(c *fiber.Ctx) error {
	agencySlug := strings.TrimSpace(c.Params("agencySlug"))
	if agencySlug == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Agency slug is required",
		})
	}

	ctx := context.Background()

	// 1. Resolve agency_id from agencySlug
	var agencyID string
	err := h.DB.QueryRow(ctx,
		`SELECT id FROM agencies WHERE slug = $1`,
		agencySlug,
	).Scan(&agencyID)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Agency workspace not found",
		})
	}

	// 2. Fetch clients for the agency (newest first)
	rows, err := h.DB.Query(ctx,
		`SELECT id, agency_id, name, contact_name, contact_email, included_rounds, created_at
		 FROM clients
		 WHERE agency_id = $1
		 ORDER BY created_at DESC`,
		agencyID,
	)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Could not fetch clients",
		})
	}
	defer rows.Close()

	// Initialize as empty slice so JSON returns [] instead of null when 0 clients exist
	clients := make([]models.Client, 0)
	for rows.Next() {
		var client models.Client
		if err := rows.Scan(
			&client.ID,
			&client.AgencyID,
			&client.Name,
			&client.ContactName,
			&client.ContactEmail,
			&client.IncludedRounds,
			&client.CreatedAt,
		); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "Failed to read client record",
			})
		}
		clients = append(clients, client)
	}

	if err := rows.Err(); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Error iterating client records",
		})
	}

	return c.Status(fiber.StatusOK).JSON(clients)
}

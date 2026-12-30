package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/YousufAnalytics/revise-api/db"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

type PinDTO struct {
	ID        string          `json:"id"`
	PinNumber int             `json:"pinNumber"`
	X         float64         `json:"x"`
	Y         float64         `json:"y"`
	Author    string          `json:"author"`
	Text      string          `json:"text"`
	Resolved  bool            `json:"resolved"`
	Replies   json.RawMessage `json:"replies"`
	CreatedAt string          `json:"createdAt"`
}

type VersionDTO struct {
	ID            string   `json:"id"`
	VersionNumber int      `json:"versionNumber"`
	ImageUrl      string   `json:"imageUrl"`
	ReleaseNote   string   `json:"releaseNote"`
	IsLocked      bool     `json:"isLocked"`
	UploadedAt    string   `json:"uploadedAt"`
	Pins          []PinDTO `json:"pins"`
}

type DeliverableDTO struct {
	ID         string       `json:"id"`
	Title      string       `json:"title"`
	ClientName string       `json:"clientName"`
	Status     string       `json:"status"`
	MaxRounds  int          `json:"maxRounds"`
	MagicToken string       `json:"magicToken"`
	ApprovedBy *string      `json:"approvedBy,omitempty"`
	ApprovedAt *string      `json:"approvedAt,omitempty"`
	Versions   []VersionDTO `json:"versions"`
}

type CreateDeliverableRequest struct {
	Title       string `json:"title"`
	ClientName  string `json:"clientName"`
	ImageUrl    string `json:"imageUrl"`
	ReleaseNote string `json:"releaseNote"`
	MaxRounds   int    `json:"maxRounds"`
}

// GET /api/agencies/:agencySlug/deliverables
func GetDeliverables(c *fiber.Ctx) error {
	ctx := context.Background()
	slug := strings.ToLower(strings.TrimSpace(c.Params("agencySlug")))

	// Auto-create agency if visiting a fresh demo slug
	var agencyID string
	err := db.Pool.QueryRow(ctx, `SELECT id FROM agencies WHERE slug = $1`, slug).Scan(&agencyID)
	if err == pgx.ErrNoRows {
		displayName := cases.Title(language.English).String(strings.ReplaceAll(slug, "-", " "))
		err = db.Pool.QueryRow(
			ctx,
			`INSERT INTO agencies (name, slug) VALUES ($1, $2) RETURNING id`,
			displayName, slug,
		).Scan(&agencyID)
	}
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	rows, err := db.Pool.Query(ctx, `
		SELECT d.id, d.title, c.name, d.status, d.max_rounds, d.magic_token, d.approved_by, d.approved_at
		FROM deliverables d
		JOIN clients c ON c.id = d.client_id
		WHERE d.agency_id = $1
		ORDER BY d.created_at DESC
	`, agencyID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	defer rows.Close()

	deliverables := make([]DeliverableDTO, 0)
	for rows.Next() {
		var d DeliverableDTO
		var approvedAt *time.Time
		if err := rows.Scan(
			&d.ID, &d.Title, &d.ClientName, &d.Status,
			&d.MaxRounds, &d.MagicToken, &d.ApprovedBy, &approvedAt,
		); err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		if approvedAt != nil {
			formatted := approvedAt.Format(time.RFC3339)
			d.ApprovedAt = &formatted
		}
		d.Versions = make([]VersionDTO, 0)
		deliverables = append(deliverables, d)
	}

	// Load versions and pins for each deliverable
	for i := range deliverables {
		vRows, err := db.Pool.Query(ctx, `
			SELECT id, version_number, file_url, COALESCE(release_note, ''), is_locked, created_at
			FROM versions
			WHERE deliverable_id = $1
			ORDER BY version_number ASC
		`, deliverables[i].ID)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}

		for vRows.Next() {
			var v VersionDTO
			var createdAt time.Time
			if err := vRows.Scan(
				&v.ID, &v.VersionNumber, &v.ImageUrl, &v.ReleaseNote, &v.IsLocked, &createdAt,
			); err != nil {
				vRows.Close()
				return c.Status(500).JSON(fiber.Map{"error": err.Error()})
			}
			if Storage != nil && v.ImageUrl != "" {
				v.ImageUrl = Storage.SignURL(ctx, v.ImageUrl, 24*time.Hour)
			}
			v.UploadedAt = createdAt.Format("Jan 02, 3:04 PM")
			v.Pins = make([]PinDTO, 0)
			deliverables[i].Versions = append(deliverables[i].Versions, v)
		}
		vRows.Close()

		for j := range deliverables[i].Versions {
			pRows, err := db.Pool.Query(ctx, `
				SELECT id, pin_number, x, y, author, text, resolved, replies, created_at
				FROM pin_comments
				WHERE version_id = $1
				ORDER BY pin_number ASC
			`, deliverables[i].Versions[j].ID)
			if err != nil {
				return c.Status(500).JSON(fiber.Map{"error": err.Error()})
			}

			for pRows.Next() {
				var p PinDTO
				var pCreated time.Time
				if err := pRows.Scan(
					&p.ID, &p.PinNumber, &p.X, &p.Y, &p.Author, &p.Text, &p.Resolved, &p.Replies, &pCreated,
				); err != nil {
					pRows.Close()
					return c.Status(500).JSON(fiber.Map{"error": err.Error()})
				}
				p.CreatedAt = pCreated.Format("Jan 02, 3:04 PM")
				deliverables[i].Versions[j].Pins = append(deliverables[i].Versions[j].Pins, p)
			}
			pRows.Close()
		}
	}

	return c.JSON(deliverables)
}

// POST /api/agencies/:agencySlug/deliverables
func CreateDeliverable(c *fiber.Ctx) error {
	ctx := context.Background()
	slug := strings.ToLower(strings.TrimSpace(c.Params("agencySlug")))

	var req CreateDeliverableRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid JSON body"})
	}
	if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.ClientName) == "" || strings.TrimSpace(req.ImageUrl) == "" {
		return c.Status(400).JSON(fiber.Map{"error": "title, clientName, and imageUrl are required"})
	}
	if req.MaxRounds <= 0 {
		req.MaxRounds = 3
	}
	if strings.TrimSpace(req.ReleaseNote) == "" {
		req.ReleaseNote = "v1 ready for client review"
	}

	var agencyID string
	err := db.Pool.QueryRow(ctx, `SELECT id FROM agencies WHERE slug = $1`, slug).Scan(&agencyID)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "Agency not found"})
	}

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	defer tx.Rollback(ctx)

	// Find or create client
	var clientID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM clients
		WHERE agency_id = $1 AND LOWER(name) = LOWER($2)
		LIMIT 1
	`, agencyID, req.ClientName).Scan(&clientID)

	if err == pgx.ErrNoRows {
		email := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.ClientName), " ", ".")) + "@clientbrand.com"
		err = tx.QueryRow(ctx, `
			INSERT INTO clients (agency_id, name, contact_name, contact_email, included_rounds)
			VALUES ($1, $2, $2, $3, $4)
			RETURNING id
		`, agencyID, req.ClientName, email, req.MaxRounds).Scan(&clientID)
	}
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	// Insert deliverable
	var deliverableID, magicToken string
	err = tx.QueryRow(ctx, `
		INSERT INTO deliverables (agency_id, client_id, title, status, max_rounds)
		VALUES ($1, $2, $3, 'In Review', $4)
		RETURNING id, magic_token
	`, agencyID, clientID, req.Title, req.MaxRounds).Scan(&deliverableID, &magicToken)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	// Insert v1
	var versionID string
	err = tx.QueryRow(ctx, `
		INSERT INTO versions (deliverable_id, version_number, file_url, release_note, is_locked)
		VALUES ($1, 1, $2, $3, false)
		RETURNING id
	`, deliverableID, req.ImageUrl, req.ReleaseNote).Scan(&versionID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	// Insert activity log
	_, err = tx.Exec(ctx, `
		INSERT INTO activities (agency_id, deliverable_id, type, client_name, deliverable_title, description)
		VALUES ($1, $2, 'upload', $3, $4, $5)
	`, agencyID, deliverableID, req.ClientName, req.Title, "Uploaded v1 of \""+req.Title+"\" and generated review link.")
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	if err := tx.Commit(ctx); err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(201).JSON(DeliverableDTO{
		ID:         deliverableID,
		Title:      req.Title,
		ClientName: req.ClientName,
		Status:     "In Review",
		MaxRounds:  req.MaxRounds,
		MagicToken: magicToken,
		Versions: []VersionDTO{
			{
				ID:            versionID,
				VersionNumber: 1,
				ImageUrl:      req.ImageUrl,
				ReleaseNote:   req.ReleaseNote,
				IsLocked:      false,
				UploadedAt:    "Just now",
				Pins:          []PinDTO{},
			},
		},
	})
}

// POST /api/assets/:id/versions
func UploadVersion(c *fiber.Ctx) error {
	ctx := context.Background()
	deliverableID := c.Params("id")
	agencyID, _ := c.Locals("agencyId").(string)

	var req struct {
		ImageUrl    string `json:"imageUrl"`
		ReleaseNote string `json:"releaseNote"`
		Note        string `json:"note"`
	}
	if err := c.BodyParser(&req); err != nil || strings.TrimSpace(req.ImageUrl) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "imageUrl is required",
		})
	}

	releaseNote := strings.TrimSpace(req.ReleaseNote)
	if releaseNote == "" {
		releaseNote = strings.TrimSpace(req.Note)
	}
	if releaseNote == "" {
		releaseNote = "New version uploaded for review"
	}

	// Ensure the deliverable exists and belongs to this agency
	var exists bool
	err := db.Pool.QueryRow(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM deliverables WHERE id = $1 AND agency_id = $2
		)`,
		deliverableID, agencyID,
	).Scan(&exists)
	if err != nil || !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "Deliverable not found",
		})
	}

	// Calculate next version number from existing versions table
	var nextVersion int
	if err := db.Pool.QueryRow(ctx,
		`SELECT COALESCE(MAX(version_number), 0) + 1
		 FROM versions
		 WHERE deliverable_id = $1`,
		deliverableID,
	).Scan(&nextVersion); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to calculate version number",
		})
	}

	// Insert new version into existing versions table
	var versionID string
	var createdAt time.Time
	err = db.Pool.QueryRow(ctx,
		`INSERT INTO versions (deliverable_id, version_number, file_url, release_note, is_locked)
		 VALUES ($1, $2, $3, $4, false)
		 RETURNING id, created_at`,
		deliverableID, nextVersion, req.ImageUrl, releaseNote,
	).Scan(&versionID, &createdAt)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to save new version",
		})
	}

	// Move deliverable back to In Review
	_, _ = db.Pool.Exec(ctx,
		`UPDATE deliverables SET status = 'In Review' WHERE id = $1`,
		deliverableID,
	)

	// Move deliverable back to In Review
	_, _ = db.Pool.Exec(ctx,
		`UPDATE deliverables SET status = 'In Review' WHERE id = $1`,
		deliverableID,
	)

	// Sign the private Backblaze B2 URL for the response only (DB keeps the raw URL)
	signedURL := req.ImageUrl
	if Storage != nil && signedURL != "" {
		signedURL = Storage.SignURL(ctx, signedURL, 24*time.Hour)
	}

	return c.Status(fiber.StatusCreated).JSON(VersionDTO{
		ID:            versionID,
		VersionNumber: nextVersion,
		ImageUrl:      req.ImageUrl,
		ReleaseNote:   releaseNote,
		IsLocked:      false,
		UploadedAt:    createdAt.Format("Jan 02, 3:04 PM"),
		Pins:          []PinDTO{},
	})
}

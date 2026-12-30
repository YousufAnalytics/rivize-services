package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ClientRoomHandler struct {
	DB *pgxpool.Pool
}

// Struct returned to the frontend
type RoomComment struct {
	ID         string   `json:"id"`
	AuthorKey  string   `json:"authorKey"`
	AuthorName string   `json:"authorName"`
	AuthorRole string   `json:"authorRole"`
	Body       string   `json:"body"`
	PinX       *float64 `json:"pinX,omitempty"`
	PinY       *float64 `json:"pinY,omitempty"`
	CreatedAt  string   `json:"createdAt"`
}

func generateToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// GET /api/client-rooms/:token
// GET /api/client-rooms/:token
// GET /api/client-rooms/:token
// GET /api/client-rooms/:token
// GET /api/client-rooms/:token
// GET /api/client-rooms/:token
func (h *ClientRoomHandler) GetRoom(c *fiber.Ctx) error {
	token := c.Params("token")
	ctx := c.Context()

	var deliverableID, title, status string
	err := h.DB.QueryRow(ctx,
		`SELECT d.id, d.title, COALESCE(d.status, '')
		 FROM client_rooms cr
		 JOIN deliverables d ON d.id = cr.deliverable_id
		 WHERE cr.share_token = $1`,
		token,
	).Scan(&deliverableID, &title, &status)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Room not found"})
	}

	type RoomVersion struct {
		ID            string `json:"id"`
		VersionNumber int    `json:"versionNumber"`
		ImageURL      string `json:"imageUrl"`
		ReleaseNote   string `json:"releaseNote"`
		UploadedAt    string `json:"uploadedAt"`
	}

	rows, err := h.DB.Query(ctx,
		`SELECT id, version_number, file_url, COALESCE(release_note, ''), created_at
		 FROM versions
		 WHERE deliverable_id = $1
		 ORDER BY version_number ASC`,
		deliverableID,
	)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load versions"})
	}
	defer rows.Close()

	versions := make([]RoomVersion, 0)
	for rows.Next() {
		var v RoomVersion
		var createdAt time.Time

		if err := rows.Scan(&v.ID, &v.VersionNumber, &v.ImageURL, &v.ReleaseNote, &createdAt); err == nil {
			if Storage != nil && v.ImageURL != "" {
				v.ImageURL = Storage.SignURL(ctx, v.ImageURL, 24*time.Hour)
			}
			v.UploadedAt = createdAt.Format("Jan 02, 3:04 PM")
			versions = append(versions, v)
		}
	}

	latestImageURL := ""
	if len(versions) > 0 {
		latestImageURL = versions[len(versions)-1].ImageURL
	}

	return c.JSON(fiber.Map{
		"deliverableId": deliverableID,
		"title":         title,
		"status":        status,
		"imageUrl":      latestImageURL, // kept for backward compatibility
		"versions":      versions,
	})
}

// POST /api/deliverables/:id/client-room
// Protected route: creates or returns the existing client room link
func (h *ClientRoomHandler) CreateOrGetRoom(c *fiber.Ctx) error {
	deliverableID := c.Params("id")
	userID, _ := c.Locals("userId").(string)
	if userID == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Unauthorized"})
	}

	ctx := c.Context()
	var roomID, shareToken string

	err := h.DB.QueryRow(ctx,
		`SELECT id, share_token FROM client_rooms WHERE deliverable_id = $1`,
		deliverableID,
	).Scan(&roomID, &shareToken)

	if err != nil {
		shareToken, err = generateToken()
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Token generation failed"})
		}

		err = h.DB.QueryRow(ctx,
			`INSERT INTO client_rooms (deliverable_id, share_token, created_by)
			 VALUES ($1, $2, $3)
			 RETURNING id, share_token`,
			deliverableID, shareToken, userID,
		).Scan(&roomID, &shareToken)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create room"})
		}
	}

	return c.JSON(fiber.Map{
		"roomId":     roomID,
		"shareToken": shareToken,
		"url":        "/client-room/" + shareToken,
	})
}

// POST /api/client-rooms/:token/presence
// Public or authenticated: pings viewer heartbeat and returns active viewers (last 30s)
func (h *ClientRoomHandler) PingPresence(c *fiber.Ctx) error {
	token := c.Params("token")
	var req struct {
		GuestID   string `json:"guestId"`
		GuestName string `json:"guestName"`
	}
	_ = c.BodyParser(&req)

	ctx := c.Context()
	var roomID, createdBy string
	if err := h.DB.QueryRow(ctx,
		`SELECT id, created_by FROM client_rooms WHERE share_token = $1`, token,
	).Scan(&roomID, &createdBy); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Room not found"})
	}

	userID, _ := c.Locals("userId").(string)
	// userName, _ := c.Locals("user_name").(string)

	viewerKey := req.GuestID
	displayName := req.GuestName
	role := "guest"

	if userID != "" {
		viewerKey = userID
		var name string
		if err := h.DB.QueryRow(ctx, `SELECT full_name FROM users WHERE id = $1`, userID).Scan(&name); err == nil && name != "" {
			displayName = name
		}
		if userID == createdBy {
			role = "owner"
		} else {
			role = "client"
		}
	}
	if displayName == "" {
		displayName = "Guest Client"
	}

	_, err := h.DB.Exec(ctx,
		`INSERT INTO client_room_viewers (room_id, viewer_key, display_name, role, last_seen_at)
		 VALUES ($1, $2, $3, $4, NOW())
		 ON CONFLICT (room_id, viewer_key)
		 DO UPDATE SET display_name = EXCLUDED.display_name, role = EXCLUDED.role, last_seen_at = NOW()`,
		roomID, viewerKey, displayName, role,
	)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Presence update failed"})
	}

	rows, err := h.DB.Query(ctx,
		`SELECT viewer_key, display_name, role, last_seen_at
		 FROM client_room_viewers
		 WHERE room_id = $1 AND last_seen_at > NOW() - INTERVAL '30 seconds'
		 ORDER BY last_seen_at DESC`,
		roomID,
	)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch viewers"})
	}
	defer rows.Close()

	type Viewer struct {
		ViewerKey   string    `json:"viewerKey"`
		DisplayName string    `json:"displayName"`
		Role        string    `json:"role"`
		LastSeenAt  time.Time `json:"lastSeenAt"`
	}
	viewers := make([]Viewer, 0)
	for rows.Next() {
		var v Viewer
		if err := rows.Scan(&v.ViewerKey, &v.DisplayName, &v.Role, &v.LastSeenAt); err == nil {
			viewers = append(viewers, v)
		}
	}

	return c.JSON(fiber.Map{
		"viewers":          viewers,
		"currentViewerKey": viewerKey,
	})
}

// GET /api/client-rooms/:token/comments
func (h *ClientRoomHandler) GetComments(c *fiber.Ctx) error {
	token := c.Params("token")
	ctx := c.Context()

	var roomID string
	if err := h.DB.QueryRow(ctx, `SELECT id FROM client_rooms WHERE share_token = $1`, token).Scan(&roomID); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Room not found"})
	}

	rows, err := h.DB.Query(ctx,
		`SELECT id, author_key, author_name, author_role, body, pin_x, pin_y, created_at
		 FROM client_room_comments
		 WHERE room_id = $1
		 ORDER BY created_at ASC`,
		roomID,
	)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch comments"})
	}
	defer rows.Close()

	type Comment struct {
		ID         string    `json:"id"`
		AuthorKey  string    `json:"authorKey"`
		AuthorName string    `json:"authorName"`
		AuthorRole string    `json:"authorRole"`
		Body       string    `json:"body"`
		PinX       *float64  `json:"pinX"`
		PinY       *float64  `json:"pinY"`
		CreatedAt  time.Time `json:"createdAt"`
	}
	comments := make([]Comment, 0)
	for rows.Next() {
		var cm Comment
		if err := rows.Scan(
			&cm.ID, &cm.AuthorKey, &cm.AuthorName, &cm.AuthorRole,
			&cm.Body, &cm.PinX, &cm.PinY, &cm.CreatedAt,
		); err == nil {
			comments = append(comments, cm)
		}
	}

	return c.JSON(fiber.Map{"comments": comments})
}

// POST /api/client-rooms/:token/comments
func (h *ClientRoomHandler) PostComment(c *fiber.Ctx) error {
	token := c.Params("token")
	var req struct {
		Body      string   `json:"body"`
		GuestID   string   `json:"guestId"`
		GuestName string   `json:"guestName"`
		PinX      *float64 `json:"pinX"`
		PinY      *float64 `json:"pinY"`
	}
	if err := c.BodyParser(&req); err != nil || req.Body == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Comment body required"})
	}

	ctx := c.Context()
	var roomID, createdBy string
	if err := h.DB.QueryRow(ctx,
		`SELECT id, created_by FROM client_rooms WHERE share_token = $1`, token,
	).Scan(&roomID, &createdBy); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Room not found"})
	}

	userID, _ := c.Locals("userId").(string)
	userName, _ := c.Locals("user_name").(string)

	authorKey := req.GuestID
	authorName := req.GuestName
	authorRole := "guest"

	if userID != "" {
		authorKey = userID
		authorName = userName
		if userID == createdBy {
			authorRole = "owner"
		} else {
			authorRole = "client"
		}
	}
	if authorName == "" {
		authorName = "Guest Client"
	}

	var id string
	var createdAt time.Time
	err := h.DB.QueryRow(ctx,
		`INSERT INTO client_room_comments (room_id, author_key, author_name, author_role, body, pin_x, pin_y)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 RETURNING id, created_at`,
		roomID, authorKey, authorName, authorRole, req.Body, req.PinX, req.PinY,
	).Scan(&id, &createdAt)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save comment"})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"comment": fiber.Map{
			"id":         id,
			"authorKey":  authorKey,
			"authorName": authorName,
			"authorRole": authorRole,
			"body":       req.Body,
			"pinX":       req.PinX,
			"pinY":       req.PinY,
			"createdAt":  createdAt,
		},
	})
}

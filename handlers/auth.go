package handlers

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/YousufAnalytics/revise-api/db"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type RegisterRequest struct {
	AgencyName string `json:"agencyName"`
	FullName   string `json:"fullName"`
	Email      string `json:"email"`
	Password   string `json:"password"`
}

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type AuthUserDTO struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
	Email    string `json:"email"`
	Role     string `json:"role"`
}

type AuthResponse struct {
	Token   string             `json:"token"`
	User    AuthUserDTO        `json:"user"`
	Agency  AgencyDTO          `json:"agency"`
	Clients []ClientSummaryDTO `json:"clients"`
	Counts  map[string]int     `json:"counts"`
}

func jwtSecret() []byte {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = "revise-dev-secret-key"
	}
	return []byte(secret)
}

func setAuthCookie(c *fiber.Ctx, token string) {
	c.Cookie(&fiber.Cookie{
		Name:     "token", // Ensure your auth middleware reads c.Cookies("token")
		Value:    token,
		HTTPOnly: true,
		Secure:   os.Getenv("ENV") == "production", // false on http://localhost
		SameSite: "Lax",
		Path:     "/",
		Expires:  time.Now().Add(7 * 24 * time.Hour),
	})
}

func generateJWT(userID, agencyID, agencySlug, role string) (string, error) {
	claims := jwt.MapClaims{
		"sub":        userID,
		"agencyId":   agencyID,
		"agencySlug": agencySlug,
		"role":       role,
		"exp":        time.Now().Add(7 * 24 * time.Hour).Unix(),
		"iat":        time.Now().Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(jwtSecret())
}

// POST /api/auth/register
func RegisterAgency(c *fiber.Ctx) error {
	ctx := context.Background()

	var req RegisterRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid JSON body"})
	}

	agencyName := strings.TrimSpace(req.AgencyName)
	fullName := strings.TrimSpace(req.FullName)
	email := strings.ToLower(strings.TrimSpace(req.Email))

	if agencyName == "" || email == "" || len(req.Password) < 6 {
		return c.Status(400).JSON(fiber.Map{
			"error": "agencyName, email, and a password of at least 6 characters are required",
		})
	}
	if fullName == "" {
		fullName = agencyName + " Admin"
	}

	slug := toSlug(agencyName)
	if slug == "" {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid agency name"})
	}

	// Ensure unique slug if another agency already took it
	var existingSlug string
	err := db.Pool.QueryRow(ctx, `SELECT slug FROM agencies WHERE slug = $1`, slug).Scan(&existingSlug)
	if err == nil {
		slug = slug + "-" + time.Now().Format("1504")
	}

	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "Failed to secure password"})
	}

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	defer tx.Rollback(ctx)

	var agency AgencyDTO
	err = tx.QueryRow(ctx, `
		INSERT INTO agencies (name, slug)
		VALUES ($1, $2)
		RETURNING id, name, slug
	`, agencyName, slug).Scan(&agency.ID, &agency.Name, &agency.Slug)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	var user AuthUserDTO
	err = tx.QueryRow(ctx, `
		INSERT INTO users (agency_id, full_name, email, password_hash, role)
		VALUES ($1, $2, $3, $4, 'Owner')
		RETURNING id, full_name, email, role
	`, agency.ID, fullName, email, string(hashedBytes)).Scan(&user.ID, &user.FullName, &user.Email, &user.Role)
	if err != nil {
		if strings.Contains(err.Error(), "unique") {
			return c.Status(409).JSON(fiber.Map{"error": "An account with this email already exists"})
		}
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	// Also add owner into team_members table so Team page is pre-populated
	_, _ = tx.Exec(ctx, `
		INSERT INTO team_members (agency_id, name, email, role, status)
		VALUES ($1, $2, $3, 'Owner', 'Active')
	`, agency.ID, fullName, email)

	if err := tx.Commit(ctx); err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	token, err := generateJWT(user.ID, agency.ID, agency.Slug, user.Role)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "Failed to generate token"})
	}

	setAuthCookie(c, token)

	return c.Status(201).JSON(AuthResponse{
		Token:   token,
		User:    user,
		Agency:  agency,
		Clients: []ClientSummaryDTO{},
		Counts: map[string]int{
			"all":               0,
			"In Review":         0,
			"Changes Requested": 0,
			"Approved":          0,
		},
	})
}

// POST /api/auth/login
func Login(c *fiber.Ctx) error {
	ctx := context.Background()

	var req LoginRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Invalid JSON body"})
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		return c.Status(400).JSON(fiber.Map{"error": "email and password are required"})
	}

	var user AuthUserDTO
	var passwordHash string
	var agency AgencyDTO

	err := db.Pool.QueryRow(ctx, `
		SELECT u.id, u.full_name, u.email, u.role, u.password_hash,
		       a.id, a.name, a.slug
		FROM users u
		JOIN agencies a ON a.id = u.agency_id
		WHERE u.email = $1
	`, email).Scan(
		&user.ID, &user.FullName, &user.Email, &user.Role, &passwordHash,
		&agency.ID, &agency.Name, &agency.Slug,
	)

	if err == pgx.ErrNoRows {
		return c.Status(401).JSON(fiber.Map{"error": "Invalid email or password"})
	}
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)); err != nil {
		return c.Status(401).JSON(fiber.Map{"error": "Invalid email or password"})
	}

	token, err := generateJWT(user.ID, agency.ID, agency.Slug, user.Role)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "Failed to generate token"})
	}

	clients, counts, err := loadWorkspaceClientsAndCounts(ctx, agency.ID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	setAuthCookie(c, token)

	return c.JSON(AuthResponse{
		Token:   token,
		User:    user,
		Agency:  agency,
		Clients: clients,
		Counts:  counts,
	})
}

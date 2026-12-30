package middleware

import (
	"os"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

func jwtSecret() []byte {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = "revise-dev-secret-key"
	}
	return []byte(secret)
}

func RequireAuth(c *fiber.Ctx) error {
	// 1. Read JWT from HttpOnly cookie (used by the React web app)
	tokenStr := c.Cookies("token")

	// 2. Fallback to Authorization header (useful for Postman / curl / mobile apps)
	if tokenStr == "" {
		authHeader := c.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			tokenStr = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if tokenStr == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "Missing authentication token",
		})
	}

	// 3. Parse and validate the JWT as you already do
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fiber.ErrUnauthorized
		}
		return jwtSecret(), nil
	})
	if err != nil || !token.Valid {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "Invalid or expired token",
		})
	}

	if claims, ok := token.Claims.(jwt.MapClaims); ok {
		c.Locals("userId", claims["sub"])
		c.Locals("agencyId", claims["agencyId"])
		c.Locals("agencySlug", claims["agencySlug"])
		c.Locals("role", claims["role"])
	}

	return c.Next()
}

func OptionalAuth(c *fiber.Ctx) error {
	// 1. Read JWT from HttpOnly cookie
	tokenStr := c.Cookies("token")

	// 2. Fallback to Authorization header
	if tokenStr == "" {
		authHeader := c.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			tokenStr = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	// No token -> continue as guest
	if tokenStr == "" {
		return c.Next()
	}

	// 3. Parse and validate the JWT; ignore invalid/expired tokens and continue as guest
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fiber.ErrUnauthorized
		}
		return jwtSecret(), nil
	})

	if err == nil && token.Valid {
		if claims, ok := token.Claims.(jwt.MapClaims); ok {
			c.Locals("userId", claims["sub"])
			c.Locals("agencyId", claims["agencyId"])
			c.Locals("agencySlug", claims["agencySlug"])
			c.Locals("role", claims["role"])
		}
	}

	return c.Next()
}

package handlers

import (
	"github.com/YousufAnalytics/revise-api/services" // Replace with your Go module name from go.mod

	"github.com/gofiber/fiber/v2"
)

type UploadHandler struct {
	Storage *services.B2Storage
}

var Storage *services.B2Storage

func (h *UploadHandler) UploadImage(c *fiber.Ctx) error {
	file, err := c.FormFile("file")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "No image file provided. Use form field 'file'.",
		})
	}

	// Basic size guard (15 MB max)
	if file.Size > 15*1024*1024 {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"error": "File size exceeds 15 MB limit.",
		})
	}

	url, err := h.Storage.UploadFile(c.Context(), file, "deliverables")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "Failed to upload image to storage.",
			"details": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"url": url,
	})
}

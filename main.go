package main

import (
	"log"
	"os"

	"github.com/YousufAnalytics/revise-api/db"
	"github.com/YousufAnalytics/revise-api/handlers"
	"github.com/YousufAnalytics/revise-api/middleware"
	"github.com/YousufAnalytics/revise-api/services"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	if err := db.Connect(); err != nil {
		log.Fatalf("Database connection error: %v", err)
	}
	defer db.Pool.Close()

	app := fiber.New(fiber.Config{
		BodyLimit: 20 * 1024 * 1024, // 20 MB
	})
	app.Use(cors.New(cors.Config{
		AllowOrigins:     "https://rivize-ui.vercel.app,http://localhost:5173", // Exact origin, NOT "*"
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization",
		AllowMethods:     "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		AllowCredentials: true, // Required when frontend uses credentials: "include"
	}))

	app.Use(logger.New())

	frontendOrigin := os.Getenv("FRONTEND_URL")
	if frontendOrigin == "" {
		frontendOrigin = "http://localhost:5173"
	}

	app.Use(cors.New(cors.Config{
		AllowOrigins: frontendOrigin,
		AllowHeaders: "Origin, Content-Type, Accept, Authorization",
		AllowMethods: "GET, POST, PUT, PATCH, DELETE, OPTIONS",
	}))

	clientHandler := &handlers.ClientHandler{DB: db.Pool}
	roomHandler := &handlers.ClientRoomHandler{DB: db.Pool}

	api := app.Group("/api")
	api.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok", "db": "neondb"})
	})

	b2Storage, err := services.NewB2Storage()
	handlers.Storage = b2Storage
	if err != nil {
		log.Fatalf("Failed to initialize Backblaze B2: %v", err)
	}

	uploadHandler := &handlers.UploadHandler{Storage: b2Storage}
	api.Post("/upload", uploadHandler.UploadImage)

	// Public Auth Routes
	api.Post("/auth/register", handlers.RegisterAgency)
	api.Post("/auth/login", handlers.Login)

	// Protected Agency Routes (wrap with middleware.RequireAuth when ready)
	api.Get("/agencies/:slug", middleware.RequireAuth, handlers.GetAgencyWorkspace)
	api.Get("/agencies/:agencySlug/assets", middleware.RequireAuth, handlers.GetDeliverables)
	api.Post("/agencies/:agencySlug/assets", middleware.RequireAuth, handlers.CreateDeliverable)
	api.Post("/agencies/:agencySlug/clients", clientHandler.CreateClient)
	api.Get("/agencies/:agencySlug/clients", clientHandler.GetClients)
	api.Post("/assets/:id/versions", middleware.RequireAuth, handlers.UploadVersion)

	// Agency-only: creates or retrieves the shareable room link
	api.Post("/deliverables/:id/client-room", middleware.RequireAuth, roomHandler.CreateOrGetRoom)

	// Public via share token, with optional agency/user identity if logged in
	api.Get("/client-rooms/:token", middleware.OptionalAuth, roomHandler.GetRoom)
	api.Post("/client-rooms/:token/presence", middleware.OptionalAuth, roomHandler.PingPresence)
	api.Get("/client-rooms/:token/comments", middleware.OptionalAuth, roomHandler.GetComments)
	api.Post("/client-rooms/:token/comments", middleware.OptionalAuth, roomHandler.PostComment)

	port := os.Getenv("PORT")
	if port == "" {
		port = "4000"
	}

	log.Printf("Revise Go/Fiber API running on http://localhost:%s/api", port)
	log.Fatal(app.Listen(":" + port))
}

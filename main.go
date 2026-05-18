package main

import (
	"log"
	"net/http"
	"os"

	"github.com/gorilla/sessions"
)

// Global variables for simplicity in this sandbox app
var (
	store *sessions.CookieStore
)

func main() {
	loadDotEnv(".env")

	// 1. Initialize Session Store (Used to remember who is logged in)
	// In production, use a secure, environment-injected random key.
	initDB()

	sessionKey := os.Getenv("SESSION_KEY")
	if sessionKey == "" {
		sessionKey = "super-secret-sandbox-key" // Fallback for local testing
	}
	store = sessions.NewCookieStore([]byte(sessionKey))

	// 2. Set up Routing (Using Go 1.22+ standard library router)
	mux := http.NewServeMux()

	// Public Routes
	mux.HandleFunc("GET /", handleHome)
	mux.HandleFunc("GET /login", handleLogin)
	mux.HandleFunc("GET /register", handleRegisterPage) // Show registration form

	// Auth Routes
	mux.HandleFunc("POST /auth/register", handleRegister) // Process registration
	mux.HandleFunc("POST /auth/login", handleBasicLogin)  // Process login
	mux.HandleFunc("GET /auth/clever/login", handleCleverLogin)
	mux.HandleFunc("GET /auth/clever/callback", handleCleverCallback)
	mux.HandleFunc("POST /logout", handleLogout)

	// Protected Routes (Require a valid session)
	mux.HandleFunc("GET /dashboard", requireAuth(handleDashboard))
	mux.HandleFunc("GET /profile", requireAuth(handleProfile))
	mux.HandleFunc("POST /sync/clever", requireAuth(handleCleverSync))

	// Assignment Routes
	mux.HandleFunc("POST /classes/{id}/assignments/new", requireAuth(handleCreateAssignment))
	mux.HandleFunc("GET /assignments/{id}", requireAuth(handleViewAssignment))
	mux.HandleFunc("POST /assignments/{id}/submit", requireAuth(handleSubmitAssignment))
	mux.HandleFunc("POST /submissions/{id}/grade", requireAuth(handleGradeSubmission))

	// Class Routes
	mux.HandleFunc("GET /classes", requireAuth(handleClasses))
	mux.HandleFunc("POST /classes/new", requireAuth(handleCreateClass))

	// Roster Routes
	mux.HandleFunc("GET /classes/{id}", requireAuth(handleClassRoster))
	mux.HandleFunc("POST /classes/{id}/add-student", requireAuth(handleAddStudent))

	// JSON API endpoints for sync verification
	mux.HandleFunc("GET /api/users", requireAuth(handleAPIUsers))
	mux.HandleFunc("GET /api/classes", requireAuth(handleAPIClasses))

	// District Admin Views
	mux.HandleFunc("GET /admin/users", requireDistrictAdmin(handleAdminUsers))
	mux.HandleFunc("GET /admin/sections", requireDistrictAdmin(handleAdminSections))
	mux.HandleFunc("GET /admin/schools", requireDistrictAdmin(handleAdminSchools))

	// Clever Vali testing
	mux.HandleFunc("GET /_clever_diagnostic", CleverDiagnosticHandler(DB))

	// Start the server
	log.Println("Hoenn Reading Coach server starting on http://localhost:8080...")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}

func handleBasicAuth(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("Processing Basic Auth..."))
}

package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gorilla/sessions"
	"golang.org/x/oauth2"
)

// Global variables for simplicity in this sandbox app
var (
	oauth2Config oauth2.Config
	verifier     *oidc.IDTokenVerifier
	store        *sessions.CookieStore
)

func main() {
	// 1. Initialize Session Store (Used to remember who is logged in)
	// In production, use a secure, environment-injected random key.
	initDB()

	sessionKey := os.Getenv("SESSION_KEY")
	if sessionKey == "" {
		sessionKey = "super-secret-sandbox-key" // Fallback for local testing
	}
	store = sessions.NewCookieStore([]byte(sessionKey))

	// 2. Initialize Google OIDC
	ctx := context.Background()
	provider, err := oidc.NewProvider(ctx, "https://accounts.google.com")
	if err != nil {
		log.Fatalf("Failed to initialize Google OIDC provider: %v", err)
	}

	// You will get these from the Google Cloud Console later
	clientID := os.Getenv("GOOGLE_CLIENT_ID")
	clientSecret := os.Getenv("GOOGLE_CLIENT_SECRET")

	oauth2Config = oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  "http://localhost:8080/auth/google/callback",
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}

	verifier = provider.Verifier(&oidc.Config{ClientID: clientID})

	// 3. Set up Routing (Using Go 1.22+ standard library router)
	mux := http.NewServeMux()

	// Public Routes
	mux.HandleFunc("GET /", handleHome)
	mux.HandleFunc("GET /login", handleLogin)
	mux.HandleFunc("GET /register", handleRegisterPage) // Show registration form

	// Auth Routes
	mux.HandleFunc("POST /auth/register", handleRegister) // Process registration
	mux.HandleFunc("POST /auth/login", handleBasicLogin)  // Process login
	mux.HandleFunc("POST /logout", handleLogout)

	// Protected Routes (Require a valid session)
	mux.HandleFunc("GET /dashboard", requireAuth(handleDashboard))
	mux.HandleFunc("GET /profile", requireAuth(handleProfile))

	// Assignment Routes
	mux.HandleFunc("POST /classes/{id}/assignments/new", requireAuth(handleCreateAssignment))
	mux.HandleFunc("GET /assignments/{id}", requireAuth(handleViewAssignment))
	mux.HandleFunc("POST /assignments/{id}/submit", requireAuth(handleSubmitAssignment))

	// Class Routes
	mux.HandleFunc("GET /classes", requireAuth(handleClasses))
	mux.HandleFunc("POST /classes/new", requireAuth(handleCreateClass))

	// Roster Routes
	mux.HandleFunc("GET /classes/{id}", requireAuth(handleClassRoster))
	mux.HandleFunc("POST /classes/{id}/add-student", requireAuth(handleAddStudent))

	// Start the server
	log.Println("Hoenn Reading Coach server starting on http://localhost:8080...")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}

// --- Stub Handlers ---
// We will move these to separate files in the 'handlers' directory next.


func handleBasicAuth(w http.ResponseWriter, r *http.Request) { w.Write([]byte("Processing Basic Auth...")) }
func handleProfile(w http.ResponseWriter, r *http.Request) { w.Write([]byte("User Profile")) }
package main

import (
	"golang.org/x/crypto/bcrypt"
	"log"
	"net/http"
)

// handleRegister creates a new user with a hashed password
func handleRegister(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "Failed to parse form", http.StatusBadRequest)
		return
	}

	email := r.FormValue("email")
	password := r.FormValue("password")
	firstName := r.FormValue("first_name")
	lastName := r.FormValue("last_name")
	role := r.FormValue("role")

	// 1. Hash the password securely
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Failed to secure password", http.StatusInternalServerError)
		return
	}

	// 2. Save the user to the database
	user := User{
		Email:        email,
		PasswordHash: string(hashedPassword),
		FirstName:    firstName,
		LastName:     lastName,
		Role:         role,
	}

	result := DB.Create(&user)
	if result.Error != nil {
		http.Error(w, "Email already exists or database error", http.StatusConflict)
		return
	}

	log.Printf("Successfully registered user: %s", email)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// handleBasicLogin verifies credentials and issues a cookie
func handleBasicLogin(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "Failed to parse form", http.StatusBadRequest)
		return
	}

	email := r.FormValue("email")
	password := r.FormValue("password")

	// 1. Find the user by email
	var user User
	result := DB.Where("email = ?", email).First(&user)
	if result.Error != nil {
		http.Error(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}

	// 2. Compare the hashed password with the typed password
	err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password))
	if err != nil {
		http.Error(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}

	// 3. Passwords match! Set the session cookie.
	session, _ := store.Get(r, "hoenn-session")
	session.Values["user_id"] = user.ID
	session.Values["role"] = user.Role
	err = session.Save(r, w)
	if err != nil {
		http.Error(w, "Failed to save session", http.StatusInternalServerError)
		return
	}

	log.Printf("User logged in: %s", email)
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// handleLogout destroys the session
func handleLogout(w http.ResponseWriter, r *http.Request) {
	session, _ := store.Get(r, "hoenn-session")
	// Deleting the user_id effectively logs them out
	delete(session.Values, "user_id")
	delete(session.Values, "role")
	session.Options.MaxAge = -1 // Tells the browser to delete the cookie
	session.Save(r, w)

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

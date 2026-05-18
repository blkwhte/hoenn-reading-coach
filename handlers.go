package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"gorm.io/gorm"
)

type DiagnosticResponse struct {
	LastSync string           `json:"last_sync"`
	Users    []DiagnosticUser `json:"users"`
}

type DiagnosticUser struct {
	CleverID  string `json:"clever_id"`
	SisID     string `json:"sis_id"`
	Email     string `json:"email"`
	AppUserID string `json:"app_user_id"`
	Status    string `json:"status"`
}

// PageData represents the data we pass to our HTML templates
type PageData struct {
	User       *User
	Classes    []Class
	Class      *Class
	Assignment *Assignment
	Message    string
}

// render is a helper function to parse and execute HTML templates
func render(w http.ResponseWriter, tmpl string, data PageData) {
	// Parse the base layout AND the specific page template
	t, err := template.ParseFiles("templates/layout.html", "templates/"+tmpl)
	if err != nil {
		http.Error(w, "Error rendering template: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Execute the "layout" template, passing in our data
	t.ExecuteTemplate(w, "layout", data)
}

// --- Page Handlers ---

func handleHome(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	render(w, "login.html", PageData{})
}

func handleRegisterPage(w http.ResponseWriter, r *http.Request) {
	render(w, "register.html", PageData{})
}

func handleDashboard(w http.ResponseWriter, r *http.Request) {
	// Our middleware stored the User in the request context
	user, ok := r.Context().Value("user").(User)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	var classes []Class
	if user.Role == "teacher" {
		DB.Where("teacher_id = ?", user.ID).Find(&classes)
	} else {
		DB.Model(&user).Association("Classes").Find(&classes)
	}

	// Pass the user and rostered classes to the template.
	render(w, "dashboard.html", PageData{User: &user, Classes: classes})
}

func handleProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value("user").(User)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	render(w, "dashboard.html", PageData{User: &user})
}

func handleClasses(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value("user").(User)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	var classes []Class

	// GORM logic based on user role
	if user.Role == "teacher" {
		// Find all classes where this user is the TeacherID
		DB.Where("teacher_id = ?", user.ID).Find(&classes)
	} else {
		// For students, find classes through the many-to-many relationship
		DB.Model(&user).Association("Classes").Find(&classes)
	}

	render(w, "classes.html", PageData{User: &user, Classes: classes})
}

func handleCreateClass(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value("user").(User)
	if !ok || user.Role != "teacher" {
		http.Error(w, "Only teachers can create classes", http.StatusUnauthorized)
		return
	}

	className := r.FormValue("name")
	if className != "" {
		newClass := Class{
			Name:      className,
			TeacherID: user.ID,
		}
		DB.Create(&newClass)
	}

	http.Redirect(w, r, "/classes", http.StatusSeeOther)
}

func handleClassRoster(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value("user").(User)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
		return
	}

	// Extract the ID from the URL (e.g., /classes/1 -> "1")
	idStr := r.PathValue("id")
	classID, _ := strconv.Atoi(idStr)

	var class Class
	// Preload both Students and Assignments
	result := DB.Preload("Students").Preload("Assignments").First(&class, classID)
	if result.Error != nil {
		http.Error(w, "Class not found", http.StatusNotFound)
		return
	}

	render(w, "roster.html", PageData{User: &user, Class: &class})
}

func handleAddStudent(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value("user").(User)
	if !ok || user.Role != "teacher" {
		http.Error(w, "Only teachers can add students", http.StatusUnauthorized)
		return
	}

	idStr := r.PathValue("id")
	classID, _ := strconv.Atoi(idStr)
	studentEmail := r.FormValue("email")

	// 1. Find the student by email
	var student User
	result := DB.Where("email = ?", studentEmail).First(&student)
	if result.Error != nil {
		http.Error(w, "Student not found. Please register them first.", http.StatusNotFound)
		return
	}

	// 2. Find the class
	var class Class
	DB.First(&class, classID)

	// 3. Add the student to the class using GORM's Association feature
	DB.Model(&class).Association("Students").Append(&student)

	// Redirect back to the roster page
	http.Redirect(w, r, "/classes/"+idStr, http.StatusSeeOther)
}

func handleCreateAssignment(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)
	if user.Role != "teacher" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	classID, _ := strconv.Atoi(r.PathValue("id"))

	// Grab the string from the form and convert it to an integer
	points, _ := strconv.Atoi(r.FormValue("max_points"))

	assignment := Assignment{
		ClassID:     uint(classID),
		Title:       r.FormValue("title"),
		Description: r.FormValue("description"),
		MaxPoints:   points, // <-- 3. Add the parsed value here!
		DueDate:     time.Now().AddDate(0, 0, 7),
	}
	DB.Create(&assignment)

	http.Redirect(w, r, "/classes/"+r.PathValue("id"), http.StatusSeeOther)
}

func handleViewAssignment(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)
	assignmentID, _ := strconv.Atoi(r.PathValue("id"))

	var assignment Assignment
	// Preload the submissions so the teacher can see who turned it in
	if err := DB.Preload("Submissions").First(&assignment, assignmentID).Error; err != nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	render(w, "assignment.html", PageData{User: &user, Assignment: &assignment})
}

func handleSubmitAssignment(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)
	if user.Role != "student" {
		http.Error(w, "Only students can submit", http.StatusUnauthorized)
		return
	}

	assignmentID, _ := strconv.Atoi(r.PathValue("id"))

	submission := Submission{
		AssignmentID: uint(assignmentID),
		StudentID:    user.ID,
		Content:      r.FormValue("content"),
		LinkURL:      r.FormValue("link_url"),
	}
	DB.Create(&submission)

	http.Redirect(w, r, "/assignments/"+r.PathValue("id"), http.StatusSeeOther)
}

func handleGradeSubmission(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)
	if user.Role != "teacher" && user.Role != "school_admin" {
		http.Error(w, "Only teachers can grade submissions", http.StatusUnauthorized)
		return
	}

	submissionID, _ := strconv.Atoi(r.PathValue("id"))
	var submission Submission
	if err := DB.First(&submission, submissionID).Error; err != nil {
		http.Error(w, "Submission not found", http.StatusNotFound)
		return
	}

	submission.Grade = r.FormValue("grade")
	DB.Save(&submission)

	http.Redirect(w, r, "/assignments/"+strconv.Itoa(int(submission.AssignmentID)), http.StatusSeeOther)
}

// Clever Vali testing
func CleverDiagnosticHandler(db *gorm.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 1. Fetch all users from the database
		var users []User
		if err := db.Find(&users).Error; err != nil {
			http.Error(w, "Failed to fetch users", http.StatusInternalServerError)
			return
		}

		// 2. Map the database users to the Diagnostic schema
		var diagUsers []DiagnosticUser
		for _, u := range users {

			// Default to active unless your model has an IsArchived/Status field
			status := u.Status
			if status == "" {
				status = "active" // Fallback just in case
			}

			// Safely handle the string pointer!
			var cleverID string
			if u.CleverUserID != nil {
				cleverID = *u.CleverUserID
			} else {
				// Skip users that don't have a Clever ID (e.g., manual users)
				// Or you can leave them in with an empty string, depending on your preference.
				continue
			}

			var sisID string
			if u.SisID != nil {
				sisID = *u.SisID
			}

			diagUsers = append(diagUsers, DiagnosticUser{
				CleverID:  cleverID,
				SisID:     sisID,
				Email:     u.Email,
				AppUserID: fmt.Sprintf("%d", u.ID),
				Status:    status,
			})
		}

		// 3. Build the final payload
		resp := DiagnosticResponse{
			LastSync: time.Now().UTC().Format(time.RFC3339),
			Users:    diagUsers,
		}

		// 4. Send the JSON response
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(resp)
	}
}

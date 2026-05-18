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

// AdminUserRow is a flattened view of a user for the admin users table,
// with all pointer fields pre-dereferenced so templates never see *string.
type AdminUserRow struct {
	ID              uint
	FirstName       string
	LastName        string
	Email           string
	Role            string
	Status          string
	SisID           string
	CleverUserID    string // empty string if not linked
	CleverLastSync  string // formatted date string, or ""
}

// DashboardStats holds aggregate counts shown on the district admin dashboard.
type DashboardStats struct {
	StudentCount     int64
	TeacherCount     int64
	SectionCount     int64
	SchoolCount      int64
	ArchivedCount    int64
	CleverLinkedCount int64
}

// AdminSectionRow is a flattened view of a class for the admin sections table.
type AdminSectionRow struct {
	ID              uint
	Name            string
	TeacherName     string
	StudentCount    int
	SchoolName      string
	CleverSectionID *string
}

// AdminSchoolRow is a flattened view of a school for the admin schools table.
type AdminSchoolRow struct {
	ID           uint
	Name         string
	SectionCount int64
	CleverID     *string
}

// PageData represents the data we pass to our HTML templates
type PageData struct {
	User         *User
	Classes      []Class
	Class        *Class
	Assignment   *Assignment
	Message      string
	Stats        *DashboardStats
	AdminUsers    []AdminUserRow
	AdminSections []AdminSectionRow
	AdminSchools  []AdminSchoolRow
	FilterRole   string
	FilterStatus string
	FilterClever bool
	WideLayout   bool // when true, layout uses container-fluid instead of container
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

	data := PageData{User: &user}

	if user.Role == "district_admin" {
		// Build aggregate stats for the district admin overview.
		var stats DashboardStats
		DB.Model(&User{}).Where("role = ?", "student").Count(&stats.StudentCount)
		DB.Model(&User{}).Where("role = ?", "teacher").Count(&stats.TeacherCount)
		DB.Model(&Class{}).Count(&stats.SectionCount)
		DB.Model(&School{}).Count(&stats.SchoolCount)
		DB.Model(&User{}).Where("status = ?", "archived").Count(&stats.ArchivedCount)
		DB.Model(&User{}).Where("clever_user_id IS NOT NULL").Count(&stats.CleverLinkedCount)
		data.Stats = &stats
	} else {
		var classes []Class
		if user.Role == "teacher" {
			DB.Where("teacher_id = ?", user.ID).Find(&classes)
		} else {
			DB.Model(&user).Association("Classes").Find(&classes)
		}
		data.Classes = classes
	}

	render(w, "dashboard.html", data)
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

// requireDistrictAdmin is a guard used by admin-only routes.
func requireDistrictAdmin(next http.HandlerFunc) http.HandlerFunc {
	return requireAuth(func(w http.ResponseWriter, r *http.Request) {
		user, ok := r.Context().Value("user").(User)
		if !ok || user.Role != "district_admin" {
			http.Error(w, "District admin access required", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleAdminUsers renders the /admin/users browsable table.
// Supports ?role=, ?status=, and ?clever=1 query filters.
func handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)

	filterRole   := r.URL.Query().Get("role")
	filterStatus := r.URL.Query().Get("status")
	filterClever := r.URL.Query().Get("clever") == "1"

	query := DB.Order("last_name asc, first_name asc")
	if filterRole != "" {
		query = query.Where("role = ?", filterRole)
	}
	if filterStatus != "" {
		query = query.Where("status = ?", filterStatus)
	}
	if filterClever {
		query = query.Where("clever_user_id IS NOT NULL")
	}

	var users []User
	query.Find(&users)

	rows := make([]AdminUserRow, 0, len(users))
	for _, u := range users {
		row := AdminUserRow{
			ID:        u.ID,
			FirstName: u.FirstName,
			LastName:  u.LastName,
			Email:     u.Email,
			Role:      u.Role,
			Status:    u.Status,
		}
		if u.SisID != nil {
			row.SisID = *u.SisID
		}
		if u.CleverUserID != nil {
			row.CleverUserID = *u.CleverUserID
		}
		if u.CleverLastSyncAt != nil {
			row.CleverLastSync = u.CleverLastSyncAt.Format("Jan 02, 2006")
		}
		rows = append(rows, row)
	}

	render(w, "admin_users.html", PageData{
		User:         &user,
		AdminUsers:   rows,
		FilterRole:   filterRole,
		FilterStatus: filterStatus,
		FilterClever: filterClever,
		WideLayout:   true,
	})
}

// handleAdminSections renders the /admin/sections browsable table.
func handleAdminSections(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)

	var classes []Class
	DB.Preload("Teacher").Preload("Students").Order("name asc").Find(&classes)

	// Build a school name lookup from CleverSchoolID -> School.Name.
	var schools []School
	DB.Find(&schools)
	schoolNameByCleverID := make(map[string]string, len(schools))
	for _, s := range schools {
		if s.CleverID != nil {
			schoolNameByCleverID[*s.CleverID] = s.Name
		}
	}

	rows := make([]AdminSectionRow, 0, len(classes))
	for _, c := range classes {
		schoolName := ""
		if c.CleverSchoolID != nil {
			schoolName = schoolNameByCleverID[*c.CleverSchoolID]
		}
		rows = append(rows, AdminSectionRow{
			ID:              c.ID,
			Name:            c.Name,
			TeacherName:     c.Teacher.FirstName + " " + c.Teacher.LastName,
			StudentCount:    len(c.Students),
			SchoolName:      schoolName,
			CleverSectionID: c.CleverSectionID,
		})
	}

	render(w, "admin_sections.html", PageData{
		User:          &user,
		AdminSections: rows,
		WideLayout:    true,
	})
}

// handleAdminSchools renders the /admin/schools browsable table.
func handleAdminSchools(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value("user").(User)

	var schools []School
	DB.Order("name asc").Find(&schools)

	rows := make([]AdminSchoolRow, 0, len(schools))
	for _, s := range schools {
		var sectionCount int64
		if s.CleverID != nil {
			DB.Model(&Class{}).Where("clever_school_id = ?", *s.CleverID).Count(&sectionCount)
		}
		rows = append(rows, AdminSchoolRow{
			ID:           s.ID,
			Name:         s.Name,
			SectionCount: sectionCount,
			CleverID:     s.CleverID,
		})
	}

	render(w, "admin_schools.html", PageData{
		User:         &user,
		AdminSchools: rows,
		WideLayout:   true,
	})
}

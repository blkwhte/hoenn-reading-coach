package main

import (
	"encoding/json"
	"net/http"
)

type apiUser struct {
	ID               uint    `json:"id"`
	Email            string  `json:"email"`
	FirstName        string  `json:"first_name"`
	LastName         string  `json:"last_name"`
	Role             string  `json:"role"`
	CleverUserID     *string `json:"clever_user_id,omitempty"`
	CleverDistrictID *string `json:"clever_district_id,omitempty"`
}

type apiClass struct {
	ID              uint    `json:"id"`
	Name            string  `json:"name"`
	TeacherID       uint    `json:"teacher_id"`
	TeacherName     string  `json:"teacher_name"`
	StudentCount    int     `json:"student_count"`
	CleverSectionID *string `json:"clever_section_id,omitempty"`
}

func handleAPIUsers(w http.ResponseWriter, r *http.Request) {
	var users []User
	DB.Order("id asc").Find(&users)

	out := make([]apiUser, 0, len(users))
	for _, user := range users {
		out = append(out, apiUser{
			ID:               user.ID,
			Email:            user.Email,
			FirstName:        user.FirstName,
			LastName:         user.LastName,
			Role:             user.Role,
			CleverUserID:     user.CleverUserID,
			CleverDistrictID: user.CleverDistrictID,
		})
	}

	writeJSON(w, out)
}

func handleAPIClasses(w http.ResponseWriter, r *http.Request) {
	var classes []Class
	DB.Preload("Teacher").Preload("Students").Order("id asc").Find(&classes)

	out := make([]apiClass, 0, len(classes))
	for _, class := range classes {
		out = append(out, apiClass{
			ID:              class.ID,
			Name:            class.Name,
			TeacherID:       class.TeacherID,
			TeacherName:     class.Teacher.FirstName + " " + class.Teacher.LastName,
			StudentCount:    len(class.Students),
			CleverSectionID: class.CleverSectionID,
		})
	}

	writeJSON(w, out)
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		http.Error(w, "failed to encode json response", http.StatusInternalServerError)
	}
}

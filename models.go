package main

import (
	"time"
	"gorm.io/gorm"
)

// User represents students, teachers, admins, etc.
type User struct {
	gorm.Model
	Email        string `gorm:"uniqueIndex;not null"`
	PasswordHash string // Used for basic auth
	GoogleID     *string `gorm:"uniqueIndex"`
	FirstName    string
	LastName     string
	Role         string // "student", "teacher", "school_admin"
	SchoolID     uint   
	Classes      []Class `gorm:"many2many:user_classes;"`
}

type School struct {
	gorm.Model
	Name  string
	Users []User
}

type Term struct {
	gorm.Model
	Name      string
	StartDate time.Time
	EndDate   time.Time
	Classes   []Class
}

type Class struct {
	gorm.Model
	Name        string
	TermID      uint
	TeacherID   uint   
	Teacher     User   `gorm:"foreignKey:TeacherID"`
	Students    []User `gorm:"many2many:user_classes;"`
	Assignments []Assignment
}

type Assignment struct {
	gorm.Model
	ClassID     uint
	Title       string
	Description string
	DueDate     time.Time
	MaxPoints   int
	Submissions []Submission
}

type Submission struct {
	gorm.Model
	AssignmentID uint
	StudentID    uint
	Content      string // e.g., A reading fluency transcript or notes
	Grade        string
}
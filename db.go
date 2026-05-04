package main

import (
	"log"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// DB is our global database connection
var DB *gorm.DB

func initDB() {
	var err error
	// This creates a file named 'hoenn.db' in your project folder
	DB, err = gorm.Open(sqlite.Open("hoenn.db"), &gorm.Config{})
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	log.Println("Database connected! Running migrations...")

	// AutoMigrate creates/updates the database tables automatically
	err = DB.AutoMigrate(
		&User{},
		&School{},
		&Term{},
		&Class{},
		&Assignment{},
		&Submission{},
		&CleverDistrictToken{},
	)
	if err != nil {
		log.Fatalf("Failed to migrate database: %v", err)
	}

	log.Println("Database setup complete.")
}

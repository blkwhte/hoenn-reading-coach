package main

import (
	"bufio"
	"log"
	"os"
	"strings"
)

// loadDotEnv loads key/value pairs from a local .env file into process env vars.
// Existing environment variables are not overwritten.
func loadDotEnv(path string) {
	file, err := os.Open(path)
	if err != nil {
		// Missing .env is fine in production or CI environments.
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		value = strings.Trim(value, `"'`)
		if key == "" {
			continue
		}

		if _, exists := os.LookupEnv(key); exists {
			continue
		}

		_ = os.Setenv(key, value)
	}

	if err := scanner.Err(); err != nil {
		log.Printf("warning: unable to fully read %s: %v", path, err)
	}
}

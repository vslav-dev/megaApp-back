package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

func LoadEnvFiles() error {
	for _, path := range envFileCandidates() {
		if fileExists(path) {
			return loadEnvFileIfExists(path)
		}
	}
	return nil
}

// envFileCandidates: the first file found in the working directory is loaded. A developer machine
// holds all three, so .env.local wins there; a server holds only its own file (.env.test or .env.prod).
func envFileCandidates() []string {
	return []string{".env.local", ".env.test", ".env.prod"}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

func loadEnvFileIfExists(path string) error {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("open env file %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		if key == "" {
			continue
		}

		if _, exists := os.LookupEnv(key); exists {
			continue
		}

		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("set env %s from %s: %w", key, path, err)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan env file %s: %w", path, err)
	}

	return nil
}

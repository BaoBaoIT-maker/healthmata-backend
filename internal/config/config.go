package config

import "os"

const (
	EnvPort     = "PORT"
	DefaultPort = "8080"
)

// Config holds server configuration loaded from environment variables.
// Gin mode is read natively by Gin from the GIN_MODE environment variable.
type Config struct {
	Port string
}

// Load reads environment variables and falls back to a safe development default.
func Load() Config {
	port := os.Getenv(EnvPort)
	if port == "" {
		port = DefaultPort
	}
	return Config{Port: port}
}

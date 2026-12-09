// Package config reads the service's settings from environment variables,
// so the same code runs on a laptop, in Docker and in CI with different
// settings, and no password is ever written in the code.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
)

// Config holds every setting the service needs.
type Config struct {
	// Port is the HTTP port the API listens on.
	Port string
	// DatabaseURL is a PostgreSQL connection string built from the DB_*
	// variables, like postgres://user:password@host:5432/name?sslmode=disable
	DatabaseURL string
}

// Load reads the configuration from environment variables:
//
//	PORT         HTTP port (default 8080)
//	DB_HOST      database host (default localhost)
//	DB_PORT      database port (default 5432)
//	DB_USER      database user (required)
//	DB_PASSWORD  database password
//	DB_NAME      database name (required)
//	DB_SSLMODE   PostgreSQL sslmode (default disable)
func Load() (Config, error) {
	user := os.Getenv("DB_USER")
	name := os.Getenv("DB_NAME")
	if user == "" || name == "" {
		return Config{}, fmt.Errorf("DB_USER and DB_NAME must be set (see .env.example)")
	}

	// Build the URL with net/url instead of string formatting, so special
	// characters in the password (like @ or /) are escaped correctly.
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, os.Getenv("DB_PASSWORD")),
		Host:     net.JoinHostPort(getenv("DB_HOST", "localhost"), getenv("DB_PORT", "5432")),
		Path:     "/" + name,
		RawQuery: url.Values{"sslmode": {getenv("DB_SSLMODE", "disable")}}.Encode(),
	}

	return Config{
		Port:        getenv("PORT", "8080"),
		DatabaseURL: u.String(),
	}, nil
}

// getenv returns the environment variable key, or fallback if it is not set.
func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

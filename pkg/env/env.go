// Package env reads the configuration of an app from environment variables,
// usually loaded from a .env file.
//
// A Reader returns the value of each variable, or its default when the
// variable is unset or empty. A value that is set but invalid, such as a
// duration without a unit, is an error: the Reader keeps every error, and Err
// returns them all, so a typo fails at startup with the name of the variable
// instead of silently falling back to the default.
//
//	r := &env.Reader{}
//	cfg := Config{
//		Port:    r.String("HTTP_SERVER_PORT", "4000"),
//		Timeout: r.Duration("HTTP_SERVER_READ_TIMEOUT", 30*time.Second),
//		Origins: r.List("HTTP_SERVER_CORS_ORIGINS"),
//		Streams: env.Uint(r, "GRPC_SERVER_MAX_CONCURRENT_STREAMS", uint32(250)),
//	}
//	if err := r.Err(); err != nil {
//		return nil, fmt.Errorf("invalid configuration: %w", err)
//	}
package env

import (
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Load reads the variables of the .env file at path into the environment. A
// variable already set in the environment keeps its value, so the real
// environment (a container, a CI job) overrides the file.
func Load(path string) error {
	return godotenv.Load(path)
}

// Get returns the value of key, without the spaces around it. It is empty
// when key is unset.
func Get(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

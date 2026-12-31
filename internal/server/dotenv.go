package server

import "github.com/sutantodadang/luncur/internal/dotenv/services"

// parseDotenv delegates to the dotenv service for existing server callers.
func parseDotenv(text string) (map[string]string, error) {
	return services.Parse(text)
}

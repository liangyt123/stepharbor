package main

import (
	"os"
	"strings"
)

func serviceURL(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return strings.TrimRight(value, "/")
	}
	return fallback
}

func ollamaURL() string {
	return serviceURL("MATH_DISCOVERY_OLLAMA_URL", "http://127.0.0.1:11434")
}

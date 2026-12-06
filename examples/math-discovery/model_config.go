package main

import (
	_ "embed"
	"encoding/json"
	"os"
	"strings"
)

//go:embed models.json
var modelConfigJSON []byte

var defaultModel = func() string {
	var config struct {
		Model string
	}
	if err := json.Unmarshal(modelConfigJSON, &config); err != nil || config.Model == "" {
		panic("invalid models.json")
	}
	return config.Model
}()

func configuredModel() string {
	if model := strings.TrimSpace(os.Getenv("MATH_DISCOVERY_MODEL")); model != "" {
		return model
	}
	return defaultModel
}

func isQwen35(model string) bool {
	return strings.HasPrefix(model, "qwen3.5:")
}

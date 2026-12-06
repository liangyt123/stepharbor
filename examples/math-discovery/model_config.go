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

func isMiniCPM5(model string) bool {
	return model == "openbmb/minicpm5-2b" || strings.HasPrefix(model, "openbmb/minicpm5-2b:")
}

func applyThinkingOptions(request map[string]any, model string, thinking bool) {
	switch {
	case isMiniCPM5(model):
		request["think"] = thinking
		predict := 256
		if thinking {
			predict = 4096
		}
		request["options"] = map[string]any{"num_ctx": 8192, "num_predict": predict}
		if !thinking {
			request["options"].(map[string]any)["temperature"] = 0
		}
	case isQwen35(model):
		request["think"] = thinking
		predict := 128
		if thinking {
			predict = 2048
		}
		request["options"] = map[string]any{"num_ctx": 4096, "num_predict": predict}
		if !thinking {
			request["options"].(map[string]any)["temperature"] = 0
		}
	}
}

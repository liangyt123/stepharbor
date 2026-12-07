package ollama

import "stepharbor/plugins/llm"

func outputSchema[T any]() (map[string]any, error) { return llm.Schema[T]() }

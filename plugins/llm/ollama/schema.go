package ollama

import "github.com/liangyt123/stepharbor/plugins/llm"

func outputSchema[T any]() (map[string]any, error) { return llm.Schema[T]() }

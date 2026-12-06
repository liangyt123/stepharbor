package main

import "testing"

func TestMiniCPMDefaultAndThinkingOptions(t *testing.T) {
	if defaultModel != "openbmb/minicpm5-2b" {
		t.Fatalf("unexpected default model: %s", defaultModel)
	}
	for _, model := range []string{defaultModel, defaultModel + ":latest", defaultModel + ":q8_0"} {
		for _, thinking := range []bool{true, false} {
			request := map[string]any{}
			applyThinkingOptions(request, model, thinking)
			if request["think"] != thinking {
				t.Fatalf("thinking not configured: %+v", request)
			}
			options := request["options"].(map[string]any)
			expected := 256
			if thinking {
				expected = 4096
			}
			if options["num_ctx"] != 8192 || options["num_predict"] != expected {
				t.Fatalf("unexpected options: %+v", options)
			}
		}
	}
}

func TestThinkingOptionsPreserveLegacyModels(t *testing.T) {
	request := map[string]any{"options": map[string]any{"num_ctx": 2048}}
	applyThinkingOptions(request, "phi4-mini-reasoning", true)
	if _, ok := request["think"]; ok {
		t.Fatal("unsupported think option added to legacy model")
	}
	applyThinkingOptions(request, "qwen3.5:4b-q4_K_M", false)
	if request["think"] != false || request["options"].(map[string]any)["num_ctx"] != 4096 {
		t.Fatalf("Qwen compatibility lost: %+v", request)
	}
}

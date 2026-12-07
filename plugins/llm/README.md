# LLM output providers

Shared Schema and GenerateJSON provide typed JSON output, bounded corrections,
strict decoding, cancellation, and domain validators. Ollama keeps its native
format schema; ChatJSON uses nonstreaming OpenAI-compatible JSON object mode
and embeds the same schema in the prompt. The endpoint, model and credentials
are configured by the operator, not by generated text. API keys are headers
only; HTTPS is required except on loopback; redirects are blocked. Each chat
request sets a 4096-token limit through max_tokens or max_completion_tokens.
Compatibility depends on provider/model support; transport failures are not
implicitly retried. No provider SDK or duplicate HTTP client is introduced.

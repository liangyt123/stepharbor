# Multi-agent review

Two independent deterministic review roles check a draft in parallel. The
coordinator applies feedback and repeats until both approve or the bounded
search limit is reached. Failed reviews cannot silently approve. The
ordered durable receipts preserve reviewer identity and feedback.
This demonstrates collaboration and a consensus gate, not an LLM quality
benchmark or a human approval substitute. Run
`go test -v ./examples/multi-agent`.

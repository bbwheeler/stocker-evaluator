# Stocker Evaluator

## Must-know details

- **Default env loading:** `.env.example` is not auto-loaded by Go. Export variables or use `golang-dotenv` if configured. Key required variable: `FMP_API_KEY`. Without it, financial data fetching silently fails.
- **LLM dependency:** Ollama serves on default port 11434. Set `LLM_BASE_URL` and verify the model (default `ornith:35b`) is pulled locally before running. Long timeouts (`LLM_TIMEOUT=30m` in `.env.example`) may be needed — confirm actual requirement.

## Tools

The Forgeji MCP (command: forgejo_mcp) can be used to execute tasks on git.wheeli.ca such as putting up a PR or MR.

Credentials for the Forgejo instance git.wheeli.ca can be found in the parent directory (../credentials.md)
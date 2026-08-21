# Stocker Evaluator

## Must-know details

- **Default env loading:** `.env.example` is not auto-loaded by Go. Export variables or use `golang-dotenv` if configured. Key required variable: `FMP_API_KEY`. Without it, financial data fetching silently fails.
- **LLM dependency:** Ollama serves on default port 11434. Set `LLM_BASE_URL` and verify the model (default `gemma4:26b`) is pulled locally before running. Long timeouts (`LLM_TIMEOUT=120m` in `.env.example`) are needed.

## Tools

Credentials for the Forgejo instance git.wheeli.ca can be found in the parent directory (../credentials.md)
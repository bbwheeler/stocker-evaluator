# Stocker Evaluator

A Go microservice that evaluates stocks across many dimensions including financial health, sentiment, leadership quality, and sector outlook—using the Piotroski F-Score, LLM-powered news analysis, and executive tenure metrics. Results are sent via a kafka topic

## Prerequisites

- Go 1.25+
- Podman 4.4+
- A [Financial Modeling Prep](https://financialmodelingprep.com) API key
- [Ollama](https://ollama.ai) with a pulled model (e.g., `ollama pull llama3`)

## Kafka Topics

This service subscribes to a kafka topic to receive the stocks to evaluate.

This service produces messages to a separate topic to send the evaluated scores.

## Scoring

Each stock receives four metrics in the range `[-1, 1]`:

| Metric | Description |
|---|---|
| `financials` | 60% Piotroski F-Score + 40% custom health metrics |
| `sentiment` | LLM-analyzed sentiment from news and social media |
| `leadership` | 60% average executive tenure + 40% CEO/CFO stability |
| `type_sentiment` | Sector/industry outlook sentiment based on company classification |

The `financials` score is composed of:

- **Piotroski F-Score (0–9)**: Profitability, leverage/liquidity, and efficiency signals comparing current and prior year financials
- **Custom metrics**: Debt-to-equity ratio, current ratio, revenue growth, net margin

The `sentiment` score is computed by:

1. Fetching news headlines from Yahoo Finance RSS and Google News RSS
2. Sending the collected text to an LLM (Ollama) for analysis
3. Parsing the LLM's response to extract a score between -1.0 (extremely negative) and 1.0 (extremely positive)

The `leadership` score is computed by:

1. Fetching executive data from the FMP Key Executives API
2. Calculating average tenure across all listed executives (60% weight)
3. Calculating stability score from CEO and CFO individual tenures (40% weight)
4. Combining into a final score in [-1, 1]

The `type_sentiment` score is computed by:

1. Fetching the company's profile from FMP to determine sector and industry
2. Searching for sector-level news using Google News RSS (e.g., "Technology sector stocks outlook")
3. Sending the collected articles to the LLM with a sector-focused prompt
4. Returning a score reflecting the sector's overall outlook and sentiment

## Project Structure

```
├── cmd/server/          Entry point
├── internal/
│   ├── analyzer/        Orchestrates all four scoring modules per symbol
│   ├── config/          Environment-based configuration
│   ├── db/              PostgreSQL repository, migrations, schema
│   ├── evaluator/       Background evaluation loop
│   ├── finance/         FMP API client, Piotroski calculation, scoring
│   ├── grpcserver/      gRPC service implementation
│   ├── leadership/      Executive tenure/stability scoring via FMP
│   ├── sentiment/       News aggregation + LLM sentiment analysis
│   └── typesentiment/   Sector/industry outlook scoring via FMP + LLM
├── proto/               Protobuf definitions
├── gen/                 Generated protobuf/gRPC code
├── docker-compose.yml   Container orchestration
└── Makefile             Build and development commands
```

## Sentiment Analysis

The sentiment scoring system uses free data sources and a local LLM:

**Data Sources:**
- Yahoo Finance RSS: `https://feeds.finance.yahoo.com/rss/2.0/headline?s={symbol}`
- Google News RSS: `https://news.google.com/rss/search?q={symbol}+stock`

**LLM Integration:**
- Compatible with Ollama API (`/api/chat` endpoint)
- Default model: `llama3`
- Sends ~20-35 articles per symbol for analysis
- Returns JSON with score, reasoning, and confidence

## Make Targets

| Target | Description |
|---|---|
| `make proto` | Generate protobuf code with buf |
| `make proto-protoc` | Generate protobuf code with protoc |
| `make tidy` | Run `go mod tidy` |
| `make build` | Build binary to `bin/tsx-evaluator` |
| `make run` | Build and run the server |
| `make docker-up` | Start all services with Docker Compose |
| `make docker-down` | Stop and remove all services |

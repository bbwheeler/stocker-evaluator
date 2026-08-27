# Kafka Migration Design Document

## 1. Current Architecture Overview

```
┌─────────────────────────────────────────────────────┐
│                    main.go                          │
│                                                      │
│   config → pgx (DB) → evaluator.New()            │
│                         evaluator.Run(ctx)         │
│                                    ↓                │
│                            ┌───────────┐           │
│     gRPC server ← Register │  cycle()  │────────→  │ tsx-tracker (gRPC)
│                            │           │             │  CompanyServiceClient
│                            │ fetchAll   │
│                            │ Symbols()  │
│                            └───────────┘           │
│                                   |                │
│                        ScoreSet → UpsertScores    │
│                                   ↓                │
│                              PostgreSQL            │
└─────────────────────────────────────────────────────┘
```

### Current Data Flow:

1. **Symbol input (inbound):** `evaluator.cycle()` connects to tsx-tracker via gRPC (`stocker/v1.CompanyServiceClient`), paginates through all companies, and pulls ticker symbols.
2. **Evaluation:** For each symbol, the evaluator runs four analysis passes in parallel:
   - Financials (Yahoo Finance → balance sheet, income statement, cash flow)
   - Sentiment (Ollama LLM → news analysis)
   - Leadership (Yahoo Finance → corporate profile)
   - Type Sentiment (Yahoo Finance sector profiles + Ollama LLM → outlook)
3. **Score storage:** Results are `UpsertScores`'d to PostgreSQL via `db.ScoreSet`.
4. **Scores output (outbound):** Available gRPC endpoints (`GetScores`, `ListScoredStocks`, `EvaluateNow`).

### Known Issues with Current Architecture:

- External dependency on the grpcserver package and gRPC for both input (tsx-tracker) and output scoring queries
- Ticker symbols are pulled via gRPC from tsx-tracker every evaluation interval — if the tracker is unreachable, no symbols get evaluated
- No event-driven composition — other services can't notify this evaluator about new tickers without calling a gRPC endpoint

---

## 2. Target Architecture with Kafka

```
┌─────────────────────────────────────────────────────┐
│                    main.go                          │
│                                                      │
│   config → pgx (DB) → kafkaconsumer.New()        │
│                         kafka producer            │
│                                    ↓                │
│                           ┌───────────┐           │
│  stock_symbols (Kafka) ├──→ cycle()  │             │
│                           │           │             │ tsx-tracker REMOVED
│                    Evaluator.New()  │             │ (no more gRPC pull)
│                            └───────────┘           │
│                                   |                │
│                        ScoreSet → Kafka producer   │
│                                  stock_scores      │
│                                    ↓                │
│     PostgreSQL                          External consumers
│                                          listen on
│                                          stock_scores
└─────────────────────────────────────────────────────┘
```

### New Data Flow:

1. **Symbol input (inbound):** An external service publishes ticker symbols to the `stock_symbols` Kafka topic. The kafkaconsumer subscribes, deserializes each message, and enqueues it for evaluation.
2. **Evaluation:** Same evaluator logic — four analysis passes with identical internal dependencies (finance, sentiment, leadership, typesentiment). No changes to the core scoring computation.
3. **Score output (outbound):** Each completed `ScoreSet` is serialized to JSON and published to the `stock_scores` Kafka topic. Other services subscribe to consume scores asynchronously.

---

## 3. New Kafka Message Schemas

### Inbound: stock_symbols (Kafka consumer)

Each message is a plain-text string containing a single ticker symbol.

```json
{
  "symbol": "SHOP.TO"
}
```

**Rationale:** Plain JSON allows easy extension later (source, priority, timestamp). Initially just `symbol`. Both backward-compatible and forward-compatible — any extra fields are silently ignored by the consumer.

### Outbound: stock_scores (Kafka producer)

Each message is a JSON-serialized `ScoreEnvelope` struct containing the full score result set.

```json
{
  "symbol": "SHOP.TO",
  "financials": 0.72,
  "sentiment": -0.15,
  "leadership": 0.88,
  "type_sentiment": 0.05,
  "growth_momentum": 0.61,
  "valuation_fairness": 0.43,
  "evaluated_at": "2025-08-17T19:41:00Z"
}
```

**Rationale:** A `ScoreEnvelope` wraps the existing `scores.ScoreSet` struct using JSON field tags. This is an explicit serialization boundary — consumers of `stock_scores` get full decoupling from this service's internal types.

---

## 4. Package Structure Changes

### Removals (4 items):

| Item | Description |
|------|-------------|
| `gen/` directory | All generated protobuf/gRPC code: `gen/stocker/v1/*.pb.go`, `gen/stocker/v1/*_grpc.pb.go` |
| `internal/grpcserver/` package | The full gRPC server implementation + all test files |
| `google.golang.org/grpc` from go.mod | Both main dependency and all indirect deps (e.g., `genproto/googleapis/rpc`) |
| `google.golang.org/protobuf` from go.mod | Both main dependency; remove indirect deps only if unused elsewhere |

### Additions (3 new packages + 1 new dependency):

| Item | Purpose | Import path |
|------|---------|-------------|
| `internal/kafkaconsumer/consumer.go` | Subscribes to `stock_symbols` topic, calls evaluator per message | `github.com/example/stocker-evaluator/internal/kafkaconsumer` |
| `internal/kafkaproducer/producer.go` | Publishes `ScoreEnvelope` to `stock_scores` topic | `github.com/example/stocker-evaluator/internal/kafkaproducer` |
| `internal/kafka/message/schema.go` | Defines `SymbolMessage` and `ScoreEnvelope` JSON structs | `github.com/example/stocker-evaluator/internal/kafka/message` |
| `github.com/segmentio/kafka-go` | Kafka client library (v0.4+) | in go.mod require |

### Package Import Graph Changes:

**Existing packages (NO changes needed — kept intact):**

| Package | What it does | Keeps gRPC deps? |
|---------|-------------|------------------|
| `internal/evaluator` | Evaluation loop + scoring logic | YES → needs removal of its gRPC+protobuf refs to tsx-tracker (see §5) |
| `internal/finance` | Yahoo Finance HTTP client | No |
| `internal/sentiment` | LLM + news sentiment | No |
| `internal/leadership` | Corporate profile analysis | No |
| `internal/typesentiment` | Sector outlook analysis | No |
| `internal/analyzer` | Parallel orchestration of scoring passes | No |
| `internal/scores` | `ScoreSet` struct definition | No |
| `internal/config` | Config loading + env vars | Needs update (§5) |
| `internal/db` (or `store`) | PostgreSQL operations via pgx | No gRPC deps — unaffected |

**Key insight about the evaluator:** The `evaluator/evaluator.go` currently imports both:
- `google.golang.org/grpc` and `google.golang.org/grpc/credentials/insecure` from our own service
- `github.com/example/tsx-tracker/gen/tsx/v1` (CompanyServiceClient) as an external gRPC consumer

These will be completely removed during the migration. The evaluator will **no longer pull symbols from tsx-tracker** — it gets symbols from Kafka messages enqueued into a work queue. This actually simplifies the evaluator significantly.

---

## 5. Configuration Changes

### New Config fields (internal/config/config.go):

```go
type Config struct {
    // Kafka configuration (NEW)
    KafkaBootstrapServers string   // e.g., "localhost:9092"
    KafkaInputTopic       string   // default "stock_symbols"
    KafkaOutputTopic      string   // default "stock_scores"
    
    // gRPC config (REMOVED - was GRPCPort int)
    
    // Kept from existing
    LLMBaseURL     string
    LLMModel       string 
    LLMTimeout     time.Duration
    EvalBatchSize  int
}
```

### New environment variables:

| Variable | Default | Description |
|----------|---------|-------------|
| `KAFKA_BOOTSTRAP_SERVERS` | `"localhost:9092"` | Comma-separated Kafka broker addresses |
| `KAFKA_INPUT_TOPIC` | `"stock_symbols"` | Topic to subscribe for incoming ticker symbols |
| `KAFKA_OUTPUT_TOPIC` | `"stock_scores"` | Topic to publish scoring results to |

### Removed environment variables:

| Variable | Was default | Action |
|----------|-------------|--------|
| `GRPC_PORT` | `50052` | Remove from config + `.env.example` |
| `TRACKER_ADDR` | `"localhost:50051"` | Remove from config (no more tracker gRPC calls) |

### Updated `.env.example`:

Rename to reflect migration and add Kafka configuration lines.

---

## 6. Evaluator Refactoring

The `evaluator/evaluator.go` needs a significant simplification. Currently it:
1. Connects to tsx-tracker via gRPC (every cycle)
2. Paginates through all companies
3. Selects unevaluated/batched candidates
4. Calls the analyzer + stores to PostgreSQL

**Post-migration**, the evaluator will:
1. Accept a channel of symbol strings (from kafkaconsumer) as its work queue
2. Process symbols from that channel one at a time (event-driven, not timer-driven)
3. Or retain an optional timer-based fallback that loads initial symbols from DB for bootstrap

### Two-phase approach recommended:

**Phase 1 — Event-driven Kafka:** The evaluator processes symbols received on a `<-chan string`. No timer loop. This is the primary path.

**Phase 2 — Bootstrap from DB (optional):** A separate init function in main.go loads any pending/queued tickers from PostgreSQL for warm-starting the Kafka pipeline, then shuts that bootstrap goroutine down.

This completely decouples symbol acquisition from internal polling logic.

---

## 7. Error Handling Strategy

| Scenario | Current Behavior | Post-migration |
|----------|-----------------|----------------|
| Kafka consumer connection fails | Service can't start (hard error) | Log + retry with exponential backoff until connected |
| Invalid message format on `stock_symbols` | Log warning, skip | Parse JSON → if invalid, log and discard; validate `symbol` field non-empty |
| Kafka producer connection fails | N/A (was writing to DB only) | Retry up to 3 times; if still failing, log + drop with error alert; downstream consumers are eventually consistent |
| Evaluation of a symbol fails | Tries next in batch | Log the specific failure; don't block on single-symbol errors |

---

## 8. Shutdown Sequence

1. Signal received (SIGINT/SIGTERM)
2. Close `stock_symbols` consumer channel → kafkaconsumer exits cleanly
3. Signal to evaluator that work is done → process remaining queue items
4. Close `stock_scores` producer → flush any pending messages, then exit
5. Close PostgreSQL connection

All steps are graceful — no abrupt termination.

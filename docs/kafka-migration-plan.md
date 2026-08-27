# Kafka Migration — Step-by-Step Implementation Plan

## Prerequisites

All steps should be executed **in order**. Each step builds on the previous one. The working branch is `feat/migrate-to-kafka`. Use `git stash` or commit intermediate work after every 3–5 related steps to preserve progress.

---

## Phase 1: Infrastructure Setup (New Packages & Dependency)

### Step 1 — Add Kafka dependency to go.mod

Run:
```bash
go get github.com/segmentio/kafka-go@v0.4.47
go mod tidy
```

Verify `github.com/segmentio/kafka-go` appears in `require`. Confirm `go build ./...` still passes (it must, since no other code changes yet).

**Success criteria:** `go.mod` contains the kafka-go dependency; `go build ./...` succeeds.

---

### Step 2 — Create `internal/kafka/message/` package with schema structs

Create `internal/kafka/message/schema.go` containing:

1. **`SymbolMessage`** struct — for deserializing from `stock_symbols` topic:
   ```go
   type SymbolMessage struct {
       Symbol string `json:"symbol"`
   }
   ```

2. **`ScoreEnvelope`** struct — for serializing to `stock_scores` topic:
   ```go
   type ScoreEnvelope struct {
       Symbol            string    `json:"symbol"`
       Financials        float64   `json:"financials"`
       Sentiment         float64   `json:"sentiment"`
       Leadership        float64   `json:"leadership"`
       TypeSentiment     float64   `json:"type_sentiment"`
       GrowthMomentum    float64   `json:"growth_momentum"`
       ValuationFairness float64   `json:"valuation_fairness"`
       EvaluatedAt       time.Time `json:"evaluated_at"`
   }
   ```

Both structs use the same field names/types as `scores.ScoreSet` where applicable. Only `SymbolEnvelope` and `SymbolMessage` are defined here — they are thin serialization wrappers that live at a clear boundary module.

**Success criteria:** File compiles; imports only standard library (`encoding/json`, `time`).

---

### Step 3 — Create `internal/kafka/message/` unit tests

Create `internal/kafka/message/schema_test.go` testing:

1. `SymbolMessage` serializes/deserializes correctly (round-trip via JSON).
2. `ScoreEnvelope` serializes/deserializes correctly (round-trip via JSON) using a populated `scores.ScoreSet`.
3. Both struct tags match the expected JSON field names in the design doc (§ "New Kafka Message Schemas").

**Success criteria:** All tests pass (`go test ./internal/kafka/message/...`).

---

### Step 4 — Create `internal/kafkaproducer/` package

Create `internal/kafkaproducer/producer.go` with:

1. A `ProducerConfig` struct wrapping topic name + Kafka bootstrap servers (derived later from config).
2. A `Producer` struct with an embedded `*kafka.Writer`.
3. **Constructor:** `NewProducers(ctx, cfg config.Config, log *slog.Logger) (*Producer, error)` that creates a kafka.Writer pointing at the output topic (`cfg.KafkaOutputTopic`). Use the default write batch size and timeout suitable for this workload (low volume: small batch is fine).
4. **Method:** `Publish(ctx context.Context, score message.ScoreEnvelope) error` that JSON-serializes the envelope and publishes it as a Message via the kafka.Writer. Returns errors from serialization or WriteMessages.
5. **Method:** `Close() error` for graceful writer teardown.

The Producer should NOT manage its own client — the kafka.Client is managed by Writer internally.

**Success criteria:** File compiles; no side effects until `NewProducer` or `Publish` is called.

---

### Step 5 — Create `internal/kafkaconsumer/` package skeleton

Create `internal/kafkaconsumer/consumer.go` with:

1. A `ConsumerConfig` struct wrapping topic name + Kafka bootstrap servers.
2. A `Consumer` struct embedding `*kafka.Reader`.
3. **Constructor:** `NewConsumer(cfg config.Config, log *slog.Logger) (*Consumer, error)` that creates a kafka.Reader for the input topic (`cfg.KafkaInputTopic`). Configure with:
   - AutoCommit: disabled (so we commit after successful processing)
   - Partition: 0 and min/offset logic appropriate for single-consumer startup
4. **Method:** `Subscribe(ctx context.Context, fn func(context.Context, string) error) error` — reads messages from the Kafka Reader in a loop. For each message, deserializes the payload as `SymbolMessage`, validates that `Symbol` is non-empty, and calls the provided function. Returns when ctx is done.
5. **Method:** `Close() error` for graceful reader teardown.

**Success criteria:** File compiles; no side effects until construction or method invocation.

---

### Step 6 — Wire schema into existing evaluator signature (interface adaptation)

The evaluator must switch from its current poll-pattern to receiving symbol strings via an in-process work channel. Modify `evaluator/evaluator.go`:

1. **Remove** all gRPC imports:
   - Delete import of `"google.golang.org/grpc"` 
   - Delete import of `"google.golang.org/grpc/credentials/insecure"`
   - Delete import of `"github.com/example/stocker-evaluator/gen/tsx/v1"`

2. **Change the `Evaluator` struct:**
   - Remove fields that were only used for gRPC interactions (none directly — the config carries `TrackerAddr`, which will be removed in Step 8).
   - Keep: `cfg *config.Config, repo Store, finCli *finance.Client, sentEv, leadEv, typeSentEv evaluator instances, log *slog.Logger`

3. **Remove** the method `fetchAllSymbols()` entirely (it depends on gRPC).

4. **Add a new method:**
   ```go
   func (e *Evaluator) Process(ctx context.Context, symbol string) error
   ```
   This replaces `evaluate(ctx, symbol)`: it should accept a single symbol string, run the same four analysis passes via `analyzer.Analyze`, and store the result. It returns immediately (no looping or batching).

5. **Remove** the method `cycle()` entirely (it called gRPC, filtered unevaluated symbols, batched, etc.).

6. **Add a new entry point method:**
   ```go
   func (e *Evaluator) Run(ctx context.Context, symbols <-chan string)
   ```
   This simply loops over `<-symbols`, calling `Process(ctx, symbol)` for each, with proper error logging and ctx-checking between iterations.

Note: Steps 3–6 can be done in one edit pass since they are all within the same file affecting a single package. The evaluator will have fewer lines and less complexity after these changes.

**Success criteria:** 
- `evaluator.go` has zero gRPC imports
- `fetchAllSymbols`, `cycle` methods are removed
- `Process(ctx, string)` and `Run(ctx, <-chan string)` are present
- All existing unit tests still pass (or are updated; see Step 10)

---

### Step 7 — Remove tsx-tracker from the replace directive in go.mod

In `go.mod`, remove or comment out:
```
replace github.com/example/tsx-tracker => ../tsx-tracker
```

Run:
```bash
go mod tidy
```

The tsx-tracker module is no longer a dependency of this repository (the gRPC client was its only user). Any remaining reference errors will be caught by the next step.

**Success criteria:** `go mod tidy` succeeds; `tsx-tracker` absent from go.mod `require` and `replace`.

---

## Phase 2: Configuration & Environment

### Step 8 — Update Config struct (add Kafka fields, remove gRPC/Tracker)

In `internal/config/config.go`:

1. **Remove** these fields from the `Config` struct:
   - `GRPCPort int`
   - `StoreAddr string` (if not used elsewhere — check if it has users; if only in config itself, remove)
   - `TrackerAddr string`

2. **Add** these fields to the `Config` struct:
   ```go
   KafkaBootstrapServers string
   KafkaInputTopic       string
   KafkaOutputTopic      string
   ```

3. **Update** `Load()` function:
   - Replace gRPC/Tracker defaults with Kafka env vars:
     - `KAFKA_BOOTSTRAP_SERVERS` → default `"localhost:9092"`
     - `KAFKA_INPUT_TOPIC` → default `"stock_symbols"`
     - `KAFKA_OUTPUT_TOPIC` → default `"stock_scores"`
   - Update the validation in Load() to check that KafkaBootstrapServers is non-empty

4. **In any tests** (`internal/config/config_test.go`) that reference grpcport, trackeraddr, or storeaddr: update them to test the new config fields.

**Success criteria:** Config struct has only valid fields; `config.Load()` produces proper defaults for new env vars. All config tests pass.

---

### Step 9 — Update `.env.example`

1. Remove these lines:
   ```
   GRPC_PORT=50052
   TRACKER_ADDR=localhost:50051
   STORE_ADDR=localhost:3500
   ```

2. Add these lines after the Evaluation behavior section:
   ```
   # --- Kafka ---
   KAFKA_BOOTSTRAP_SERVERS=localhost:9092
   KAFKA_INPUT_TOPIC=stock_symbols
   KAFKA_OUTPUT_TOPIC=stock_scores
   ```

**Success criteria:** `.env.example` has no gRPC/tracker references; Kafka env vars are present.

---

## Phase 3: Removing Old Code

### Step 10 — Remove `internal/grpcserver/` package entirely

Delete the entire directory and all files:
```bash
rm -rf internal/grpcserver/
```

After deletion, verify that no remaining file imports it:
```bash
grep -r "internal/grpcserver" --include="*.go"
```

If any other code references `grpcserver` (e.g., in tests), update those references. Since the previous step removed the gRPC server from `main.go`, there should be none.

**Success criteria:** No files under `internal/grpcserver/`; no imports of `"github.com/example/stocker-evaluator/internal/grpcserver"` anywhere.

---

### Step 11 — Remove `gen/` directory entirely

Delete the entire directory and all files:
```bash
rm -rf gen/
```

After deletion, verify that no remaining file imports from it:
```bash
grep -r '"github.com/example/stocker-evaluator/gen/' --include="*.go"
```

The tsx-tracker submodule (`../tsx-tracker`) is not under this repository's control — if there are any generated files **inside** the tsx-tracker submodule (e.g., in a `gen/tsx/v1` that was copied here), those should **not** be deleted yet unless they're clearly duplicated.

**Success criteria:** No files under `gen/`; no imports of `"github.com/example/stocker-evaluator/gen/"` from any Go file.

---

### Step 12 — Remove gRPC and protobuf dependencies from go.mod

These packages should now have **zero direct or indirect references**:

```bash
go mod tidy
```

Before running `go mod tidy`, verify with:
```bash
grep -r "google.golang.org/grpc" --include="*.go" | wc -l
grep -r "google.golang.org/protobuf" --include="*.go" | wc -l
```

If those counts are both `0`, then `go mod tidy` will clean up the dependencies. If not, there's leftover code (re-check Steps 4, 10, 11).

After running go mod tidy, verify that `google.golang.org/grpc` and `google.golang.org/protobuf` no longer appear in `require`.

**Success criteria:** `require` section of go.mod contains no grpc or protobuf packages; `go build ./...` succeeds.

---

## Phase 4: Wiring the New Main Function

### Step 13 — Rewrite `cmd/server/main.go` end-to-end

Completely rewrite `main.go` to wire the Kafka-based architecture. The new main.go should:

1. **Imports:**
   - Remove ALL gRPC/protobuf imports (`google.golang.org/grpc`, etc.)
   - Remove the import of `"github.com/example/stocker-evaluator/gen/tsx/v1"`
   - Remove the import of `"github.com/example/stocker-evaluator/internal/grpcserver"`
   - Add imports for: `kafkaconsumer`, `kafkaproducer`, `kafka/message`, and keep DB, evaluator, finance, sentiment, leadership, typesentiment, config

2. **Bootstrap sequence (new order):**
   ```go
   1a. Load config → cfg
   1b. Context+signal handling (same as before)
   2a. Connect PostgreSQL + migrate (same as before)
   3. Create evaluator (New(cfg, repo, ...), same constructor call)
   4. Create Kafka producer (kafkaproducer.NewProducer(ctx, cfg, log))
   5. Create symbol channel: symCh := make(chan string, cfg.EvalBatchSize)
   6. Start evaluator process loop in background: go eval.Run(ctx, symCh)
   7. Create Kafka consumer (kafkaconsumer.NewConsumer(cfg, log))
   8. Wire consumer to evaluator: go consumer.Subscribe(ctx, func(ctx, symbol string) error { symCh <- symbol; return nil })
   9. Signal handling goroutine: on SIGINT/SIGTERM → close consumer → close producer → signal context cancellation
   ```

3. **Signal handling (new):** Instead of `grpcSrv.GracefulStop()`, the shutdown sequence should:
   - Close the consumer channel
   - Give a brief grace period for processing pending symbols
   - Close the producer (flush and disconnect)
   - Return with success

4. **Logging:** Replace `"gRPC server listening"` log line with something like `"kafka pipeline ready"` listing both input/output topics.

**Success criteria:** main.go compiles; no gRPC protobuf or grpcserver imports remain in the package.

---

### Step 14 — Update deploy/install.sh for removed gen/gRPC artifacts

In `deploy/install.sh`:
- Line 16 currently removes `bin/` and `gen/` before build: `"rm -rf "$INSTALL_DIR/bin" "$INSTALL_DIR/gen""`. Keep the `gen/` removal if it still applies to other generated files, or remove just the gen reference.

- Add environment variable lines for Kafka configuration in the env file section (around line 43).

**Minor edit only** — don't refactor the entire script. Just ensure no references remain to gRPC-tracker connection strings that are no longer needed.

**Success criteria:** Script still works; env file template includes `KAFKA_` variables.

---

## Phase 5: Testing & Validation

### Step 15 — Update evaluator/evaluator_test.go (major rewrite)

The existing test relies on:
- `bufconn` from gRPC (for mock tracker)
- `stockerv1.NewCompanyServiceClient(tracker)` pattern for connecting to the mock

**New approach:** Replace the entire test file's testing strategy. The evaluator now has:
- `Process(ctx, symbol)` — unit-testable in isolation (no gRPC needed at all)
- `Run(ctx, <-chan string)` — integration-style with a controlled channel

Test cases to write:
1. `TestProcess_SingleSymbol` — call Process with a single symbol; verify logger output contains evaluated results for that symbol
2. `TestProcess_RepoError` — mock the repo error path and verify error is logged without panicking
3. `TestRun_ProcessesMultipleSymbols` — pump multiple symbols through the channel, verify all hit Process
4. `TestRun_ContextCancellationStopsProcessing` — send a symbol then cancel context; verify goroutine exits

Since all scoring functions (finance, sentiment, etc.) remain untouched, no external integration fixtures are needed — just mock the repo interface as before.

**Success criteria:** All tests compile and pass (`go test ./internal/evaluator/...`)

---

### Step 16 — Write unit tests for kafkaconsumer

Create `internal/kafkaconsumer/consumer_test.go`:

1. **Test consumer receives messages correctly** — use a mock producer to write known symbols to a real Kafka topic (or test with an embedded/in-memory approach if possible). For minimal testing without Kafka infrastructure, at minimum test that the JSON deserialization round-trip works and that empty/invalid payloads are handled gracefully (skip + log).

2. If running full integration tests requires actual Kafka infrastructure, create a `consumer_mock_test.go` with a test double for the reader interface. Consider if it's worth the complexity or if manual testing against a real Kafka broker will suffice.

**Success criteria:** Tests compile and run; minimum verification that consumer reads and forwards messages correctly.

---

### Step 17 — Write unit tests for kafkaproducer

Create `internal/kafkaproducer/producer_test.go`:

1. Test JSON serialization of ScoreEnvelope (reuses schema_test round-trip).
2. Test that Publish errors are propagated.
3. If possible, connect to a test Kafka instance and verify messages arrive on the topic. Otherwise, test serialization + error-path behavior without real Kafka.

**Success criteria:** Tests compile; basic functionality verified.

---

### Step 18 — Integration smoke test

Deploy against a real Kafka infrastructure (or local Kafka via Docker/K3d) and verify end-to-end:

1. Start the service; confirm log prints `"kafka pipeline ready"` with correct input/output topics
2. Publish a test symbol to `stock_symbols` via kafka-console-producer:
   ```bash
   echo '{"symbol":"AAPL"}' | kafka-console-producer --topic stock_symbols
   ```
3. Confirm the service logs the evaluation of `AAPL` and publishes results to `stock_scores`
4. Consumers on `stock_scores` receive the ScoreEnvelope in JSON format

**Success criteria:** End-to-end flow works: publish symbol → service evaluates → publish score → downstream consumer receives structured data.

---

## Phase 6: Cleanup & Finalization

### Step 19 — Remove remaining unused files/directories

Check for and clean up:
- Any `.proto` files that were local to this repo (if present)
- The `StoreAddr`, `TRACKER_ADDR`, or `GRPC_PORT` references in any configuration documentation, scripts, or Docker/Containerfile configs
- The `quadlet/tsx-evaluator.container` Quadlet file (in `deploy/quadlet/`) should be updated to remove gRPC port bindings and add Kafka-related config env vars

**Success criteria:** Zero dead references to removed functionality.

---

### Step 20 — Final `go mod tidy`, build check, and test pass

Run the full validation sequence:
```bash
go mod tidy
go vet ./...
go build ./cmd/server/
go test ./...
```

Verify that:
- Build succeeds with **zero** grpc/go/protobuf dependencies in the dependency graph (check `go list -m`)
- All tests pass or are intentionally skipped (with a reason noted)
- The binary starts without errors when Kafka is available and config is set

**Success criteria:** Complete build + test pipeline passes; no remaining gRPC/protobuf references anywhere in the codebase.

---

## Summary of Steps

| # | Task | Complexity | Dependencies |
|---|------|-----------|-------------|
| 1 | Add kafka-go to go.mod | Trivial | None |
| 2 | Create kafka/message/schema.go | Easy | — |
| 3 | Test schema structs | Easy | Step 2 |
| 4 | Create kafkaproducer package | Moderate | Steps 2 |
| 5 | Create kafkaconsumer package skeleton | Moderate | Step 3 |
| 6 | Refactor evaluator: remove gRPC, add channel-based Process/Run | Hard | None (standalone refactor) |
| 7 | Remove tsx-tracker replace from go.mod + tidy | Trivial | Step 6 complete |
| 8 | Update config struct and Load() | Moderate | — |
| 9 | Update .env.example | Trivial | Step 8 |
| 10 | Delete internal/grpcserver/ | Trivial (destructive) | — |
| 11 | Delete gen/ directory | Trivial (destructive) | — |
| 12 | Remove grpc/go protobuf deps via go mod tidy | Trivial | Steps 10, 11 |
| 13 | Rewrite cmd/server/main.go | Hard | All previous steps |
| 14 | Update deploy/install.sh for Kafka env vars | Easy | Step 8 |
| 15 | Rewriter evaluator tests | Moderate-Hard | Step 6 |
| 16 | Unit test kafkaconsumer | Moderate | Step 5 |
| 17 | Unit test kafkaproducer | Moderate | Step 4 |
| 18 | Integration smoke test against real Kafka | Medium | All code + Kafka infra |
| 19 | Remove remaining dead references | Easy | — |
| 20 | Final go mod tidy, build check, full test pass | Trivial | All previous steps |

**Total: 20 atomic tasks.** Each is independently verifiable and can be executed by another agent in this exact order.

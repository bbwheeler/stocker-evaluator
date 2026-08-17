# Architecture Changes: Move Score Storage from PostgreSQL to stocker-store gRPC

## 1. Summary

The TSX Evaluator will stop persisting scores in its own PostgreSQL `evaluations` table and instead send all score data to the `stocker-store` service via the existing `UpdateScore` gRPC RPC.

stocker-store already has an `UpdateScore` RPC that accepts individual category/value pairs (`symbol`, `exchange`, `category`, `value`) and handles in-place snapshot updates with historical entry creation. This matches exactly what TSX Evaluator needs — it will keep sending scores one category at a time to stocker-store instead of upserting them locally.

## 2. Current Architecture

```
┌───────────────────────────┐
│   tsx-tracker (gRPC)      │
│   :50051                  │◄────── Evaluator pulls symbols
└───────────┬───────────────┘
            │
            ▼
┌───────────────────────────┐     ┌──────────────┐     ┌────────────┐
│   TSX Evaluator           │────►│Yahoo Finance │     │Google News │
│   background loop          │────►│  / LLM       │     │RSS        │
│                           │     └──────────────┘     └────────────┘
│  analyzer.Analyze()       │
│         │                 │
│         ▼                 │
│  db.ScoreSet (symbol +   │
│   financials, sentiment,  │
│   leadership, type_sent.  │
│         │                 │
│         ▼                 │
│  repo.UpsertScores()     │
│         │                 │
│         ▼                 │
│  PostgreSQL               │
│  evaluations table        │
│                           │
│  Evaluator gRPC server:   │
│   GetScores (read from DB)│
│   ListScoredStocks        │
│   EvaluateNow / Evaluate  │
└───────────────────────────┘
```

The evaluator both **produces** scores (via the analyzer and 4 scoring modules) and **persists** them in its own PostgreSQL `evaluations` table. It also serves score reads via its own gRPC server (`GetScores`, `ListScoredStocks`).

## 3. Target Architecture

```
┌───────────────────────────┐     ┌──────────────┐     ┌────────────┐
│   tsx-tracker (gRPC)      │────►│Yahoo Finance │     │Google News │
└───────────┬───────────────┘     │  / LLM       │     │RSS        │
            │                      └──────────────┘     └────────────┘
            ▼                           │                    │
┌───────────────────────────┐     ┌────▼────────────────────▼────┐
│   TSX Evaluator           │     │  stocker-store (gRPC)        │
│   background loop          │     │                              │
│                           │     │  UpdateScore RPC             │
│  analyzer.Analyze()       │     │  ┌─── symbol               │
│         │                 │     │      ├─── category          │
│         ▼                 │     │      ├─── value             │
│  db.ScoreSet (symbol +   │     │      └─── exchange?          │
│   6 scoring categories)  │     └─────►┴──────────────────────┤
│                           │                                   │  scores table    │
│  gRPC server:             │                                   │  historical      │
│   GetScores        ◄──────┼─────►  (no longer implemented)   │  data            │
│   ListScoredStocks ◄──────┼─────►  (delegates to store)      │                  │
│   EvaluateNow / Evaluate │                                                   │
└───────────────────────────┘                                   └──────────────────┘
                                                                          │
                                                                    PostgreSQL
```

The evaluator **produces** scores the same way, but **sends them via gRPC** to stocker-store for persistence. The local DB is removed. Score reads from clients are served by delegating to stocker-store's `GetScores` RPC.

## 4. Changes Required

### 4.1 Evaluator Module (`internal/evaluator/evaluator.go`)

**Remove:**
- `repo *db.Repository` field and constructor parameter
- All `repo.UpsertScores()` calls in the `cycle()` method (lines ~120)
- The call to `countAll`, `evaluatedSymbols`, `ListOrdered` methods that are used by cycle logic

**Add:**
- A `stockerv1.StockStoreClient` field and constructor parameter (gRPC client for stocker-store)
- After `analyzer.Analyze()` returns a `*db.ScoreSet`, loop over all 6 score categories (`financials`, `growth_momentum`, `sentiment`, `leadership`, `type_sentiment`, `valuation_fairness`) and call `UpdateScore` RPC per category

**Keep:**
- tsx-tracker gRPC client connection (pulling symbols)
- All 4 scoring module references
- The cycle scheduling logic (`EvalInterval`, batch size, shuffle)

**Cycle method changes:**

```go
// OLD (what gets removed)
scoreSet := analyzer.Analyze(ctx, financeClient, ..., symbol)
err = e.repo.UpsertScores(ctx, scoreSet) // removed

// NEW (what replaces it)
scoreSet := analyzer.Analyze(ctx, financeClient, ..., symbol)
categories := map[string]float64{
    "financials":        scoreSet.Financials,
    "growth_momentum":   scoreSet.GrowthMomentum,
    "sentiment":         scoreSet.Sentiment,
    "leadership":        scoreSet.Leadership,
    "type_sentiment":    scoreSet.TypeSentiment,
    "valuation_fairness":scoreSet.ValuationFairness,
}
for category, value := range categories {
    _, err = e.storeClient.UpdateScore(ctx, &stockerv1.UpdateScoreRequest{
        Symbol:   symbol,
        Category: category,
        Value:    value,
    })
    // ...handle error (log + continue or return)
}
```

**Impact on rebalancing:** The current cycle uses `repo.EvaluatedSymbols()` and `repo.CountAll()` to determine which symbols have been scored for rebalancing candidates. These calls must now query stocker-store instead — likely via a new RPC on the store's proto (e.g., `ListStocksWithScores` or similar), or by caching evaluated symbols in memory. If stocker-store lacks an equivalent endpoint, add one; document it as a new proto RPC.

### 4.2 Database Module (`internal/db/`) — Entirely removed

**Remove:**
- `internal/db/repository.go` — the entire file (194 lines)
- `internal/db/migrations_embed.go` — Go embed of migration SQL
- `internal/db/migrations/0001_init.sql` — schema definition and indexes
- Everything in `internal/db/`

**What this eliminates:**
- The `evaluations` PostgreSQL table (column: symbol, financials, sentiment, leadership, type_sentiment, growth_momentum, valuation_fairness, evaluated_at)
- All SQL queries (`UpsertScores`, `GetBySymbol`, `ListOrdered`, `CountAll`, `EvaluatedSymbols`)
- The `ScoreSet` model (`db.ScoreSet`) — move to its own file under a shared package or into the proto conversion layer
- Composite score expression builder (`BuildCompositeExpr`) — this was local SQL only, no longer needed since stocker-store doesn't support composite scoring. Stocker-store's `GetTopStocks` sorts by a single category.

### 4.3 gRPC Server (`internal/grpcserver/server.go`)

**`GetScores`:** Replace `repo.GetBySymbol()` with a call to stocker-store's `GetScores(symbol, "", "")`. Convert the response from `stockerv1.ScoreHistory` into a local `*db.ScoreSet` (or new struct) for the protobuf conversion.

**`ListScoredStocks`:** Cannot be served directly since stocker-store has no equivalent of the composite-weighted sort that TSX Evaluator implements (`BuildCompositeExpr`). Options:
1. Request stocker-store add a `GetTopStocks` endpoint with weighted scoring support (matches their `GetTopStocksRequest`)
2. Fetch individual scores via multiple `GetScores` calls and compute composites in-memory (inefficient, not recommended)
3. Remove this RPC from TSX Evaluator and point clients to stocker-store's `GetTopStocks` instead (single-metric only)

**Recommendation:** Implement option 1 — ask stocker-store to expose a weighted-score listing endpoint matching their existing `GetTopStocks` signature (already supports single-category top-N). The composite-weighting logic from TSX Evaluator can be moved into stocker-store.

### 4.4 Analyzer Module (`internal/analyzer/analyzer.go`) — No changes

The analyzer produces `*db.ScoreSet`. If the database module is removed, refactor this return type:
- Move `ScoreSet` struct definition to its own package (e.g., `stockerv1` or a new `analyzer` types file) that doesn't depend on DB code
- Alternatively have `Analyze()` return all 6 raw categories as a map and let the caller construct proto/DB messages

### 4.4 Configuration (`internal/config/config.go`)

**Remove:**
- All PostgreSQL connection fields (`DBHost`, `DBPort`, `DBName`, `DBUser`, `DBPassword`, etc.)
- The config loading/parsing for DB environment variables (`DB_` prefix variables)

**Add:**
- Stocker-store gRPC connection fields: `StoreAddr` (default `"localhost:3500"`)
- Optional TLS/mTLS config if stocker-store requires authenticated connections

### 4.6 Server Entry Point (`cmd/server/main.go`)

**Remove:**
- PostgreSQL pool creation and connection setup
- Migration auto-application code (lines ~51)
- `db.NewRepository()` constructor call
- Injection of repo into evaluator and gRPC server constructors

**Add:**
- Stocker-store gRPC client dial to the configured address
- Pass stocker-store client into evaluator constructor instead of DB repo
- Update gRPC server construction (no more repository dependency)
- Remove all `defer pool.Close()` cleanup code

### 4.7 Proto Files (`proto/stocker/v1/evaluator.proto`) — No changes needed

The local proto defines scores and RPCs that are already compatible with stocker-store's data model in terms of values (`double` for scores, category-based classification). The `ScoreSet` message maps to what the evaluator produces. The local proto can be deleted (or kept briefly as a shared types definition) — clients will interact with stocker-store directly or via an adapter wrapper.

### 4.8 Dependency Management (`go.mod`)

**Remove:**
- Any references to PostgreSQL drivers used by tsx-evaluator's repo layer (`github.com/jackc/pgx/v5` if not needed elsewhere)
- The `DB_*` environment variable references from `.env.example`

### 4.9 Embed / Build Infrastructure

**Remove:**
- `db/migrations_embed.go` — no more embedded SQL
- Any `go:generate` directives for DB schema embedding
- Docker Compose PostgreSQL dependency if it's solely for tsx-evaluator (stocker-store has its own DB)

### 4.10 Testing

**New tests:**
- Evaluator integration tests against a mock stocker-store gRPC server that verifies `UpdateScore` is called per score category after each analysis cycle
- Test that all 6 score categories are sent (including 0-valued ones like `growth_momentum`, `valuation_fairness`)

**Removed tests:**
- All DB repo tests (`repository_test.go` if present, or any `TestUpsertScores`, `TestGetBySymbol`, etc.)
- Migration application tests
- Any integration test connecting to a real PostgreSQL instance for evaluation scoring

## 5. New Proto RPC Required in stocker-store

If stocker-store doesn't already provide an endpoint equivalent to "list all evaluated symbols" or "list stocks with their scores," add:

```protobuf
rpc ListEvaluatedStocks(ListEvaluatedStocksRequest) returns (ListEvaluatedStocksResponse) {
  // Returns symbols that have at least one score in the store.
}

rpc GetScoresWithAllCategories(GetScoresWithAllCategoriesRequest) returns (ScoreSetWithCategory) {
  // Returns all scored categories for a symbol (not just latest of one category).
}
```

Alternatively, stocker-store can expose its existing `GetScores` to return all categories at once (currently it takes a single `category` parameter per request). Adding support for an "all categories" query (`category: ""`) would avoid the need for a new RPC.

## 6. Exchange Field Consideration

stocker-store's schema includes an `exchange` column as part of the stock identity. TSX Evaluator currently has no concept of exchanges — it only deals with symbols. When sending scores via `UpdateScore`, the evaluator must:
- Either omit the exchange (pass empty string and let stocker-store handle defaulting)
- Or always use a default exchange value (e.g., `"TSX"` or `"ALL"`)
- Document this as a convention in both services

If tsx-evaluator gains multi-exchange support later, the evaluator would need to fetch symbols per-exchange from tsx-tracker and send scores with the appropriate exchange field.

## 7. Risk / Gap Analysis

| Risk | Detail | Mitigation |
|------|--------|------------|
| **Lost rebalancing logic** | Cycle uses `repo.EvaluatedSymbols()` to fill batch slots with already-scored stocks after unevaluated ones are processed | stocker-store needs an endpoint for this; add it or cache evaluated set in-memory across cycle iterations |
| **No composite scoring in stocker-store** | stocker-store only supports single-category top-N queries (per design.md) | Keep the composite scoring logic in TSX Evaluator and either delegate to store's `GetTopStocks` + client-side computation, or add weighted sorting to stocker-store |
| **Score freshness inconsistency** | stocker-store creates a new history row on every `UpdateScore` call — 6 RPCs per evaluation cycle increases write pressure | Batch writes in TSX Evaluator; consider adding an `UpdateScoresBatch` RPC to stocker-store later |
| **Tight coupling between proto types** | ScoreSet lives across two repos' protos (evaluator proto vs. store's messages) | Keep evaluator's proto unchanged; map to store's `UpdateScoreRequest` format at the call site |

## 8. Migration Path

1. Add stocker-store gRPC dependency and client code to tsx-evaluator
2. Run both services locally simultaneously (dual-write temporarily: upsert to local DB AND send scores to store)
3. Remove PostgreSQL connection, repo layer, and all local DB initialization from the evaluator
4. Point `GetScores` reads to stocker-store in the gRPC server
5. Update `.env.example` with `STORE_ADDR=localhost:3500` instead of `DB_*` variables
6. Delete the entire `internal/db/` directory after confirming stocker-store has all needed endpoints
7. Run integration tests against a live stocker-store instance (can be spun up via its existing Containerfile/podman config)

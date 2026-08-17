# Architecture Changes: Move Score Storage from PostgreSQL to stocker-store gRPC

## 1. Summary

The Stocker Evaluator will not persist scores in its own PostgreSQL `evaluations` table and instead send all score data to a kafka topic.

The evaluator **produces** scores the same way, but **sends them via kafka topic**. The local DB is removed. Score reads from clients are served from a separate kafka topic.

## 4. Changes Required

**Cycle method changes:**

```go

// NEW 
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

**Impact on rebalancing:** The old cycle uses `repo.EvaluatedSymbols()` and `repo.CountAll()` to determine which symbols have been scored for rebalancing candidates. Now it takes stocks from kafka messages.

### 4.3 Kafka

Subscribe to a kafka topic to get stock messages (consisting of stock symbol, exchange, and timestamp)

### 4.4 Analyzer Module (`internal/analyzer/analyzer.go`) — No changes

The analyzer produces `*db.ScoreSet`. If the database module is removed, refactor this return type:
- Move `ScoreSet` struct definition to its own package (e.g., `stockerv1` or a new `analyzer` types file) that doesn't depend on DB code
- Alternatively have `Analyze()` return all 6 raw categories as a map and let the caller construct proto/DB messages

### 4.4 Configuration (`internal/config/config.go`)

**Remove:**
- All PostgreSQL connection fields (`DBHost`, `DBPort`, `DBName`, `DBUser`, `DBPassword`, etc.)
- The config loading/parsing for DB environment variables (`DB_` prefix variables)

**Add:**
- Kafka config

### 4.6 Server Entry Point (`cmd/server/main.go`)

**Add:**
- Kafka topic subscriptions

### 4.8 Dependency Management (`go.mod`)

**Remove:**
- Any references to PostgreSQL drivers used by tsx-evaluator's repo layer (`github.com/jackc/pgx/v5` if not needed elsewhere)
- The `DB_*` environment variable references from `.env.example`
- Add kafka

### 4.9 Embed / Build Infrastructure

### 4.10 Testing

**New tests:**
- Evaluator integration tests against a mock kafka cluster
- Test that all 6 score categories are sent (including 0-valued ones like `growth_momentum`, `valuation_fairness`)

**Removed tests:**
- All DB repo tests (`repository_test.go` if present, or any `TestUpsertScores`, `TestGetBySymbol`, etc.)
- Migration application tests
- Any integration test connecting to a real PostgreSQL instance for evaluation scoring

## 6. Exchange Field Consideration

The kafka message schema includes an `exchange` column as part of the stock identity.

## 8. Migration Path

TODO
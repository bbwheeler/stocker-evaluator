package scores

import "time"

type ScoreSet struct {
	Symbol            string
	Financials        float64
	Sentiment         float64
	Leadership        float64
	TypeSentiment     float64
	GrowthMomentum    float64
	ValuationFairness float64
	EvaluatedAt       time.Time
}

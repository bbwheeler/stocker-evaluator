package analyzer

import (
	"context"
	"log/slog"
	"strings"

	"github.com/example/stocker-evaluator/internal/finance"
	"github.com/example/stocker-evaluator/internal/leadership"
	"github.com/example/stocker-evaluator/internal/scores"
	"github.com/example/stocker-evaluator/internal/sentiment"
	"github.com/example/stocker-evaluator/internal/typesentiment"
)

// Analyze fetches real financial data for symbol and returns a ScoreSet.
// Each field holds a score in [-1, 1]:
//   - Financials: Piotroski-based financial health score
//   - Sentiment: LLM-analyzed sentiment from news and social media
//   - Leadership: Executive tenure and stability score
//   - TypeSentiment: Sector/industry outlook sentiment score
func Analyze(ctx context.Context, financeClient *finance.Client, sentimentEv *sentiment.Evaluator, leadershipEv *leadership.Evaluator, typeSentEv *typesentiment.Evaluator, symbol string, log *slog.Logger) scores.ScoreSet {
	yahoo := toYahooSymbol(symbol)

	finEv := finance.NewEvaluator(financeClient, log)
	financialScore := finEv.Evaluate(ctx, yahoo)
	sentimentScore := sentimentEv.Evaluate(ctx, yahoo)
	leadershipScore := leadershipEv.Evaluate(ctx, yahoo)
	typeSentimentScore := typeSentEv.Evaluate(ctx, yahoo)

	return scores.ScoreSet{
		Symbol:        symbol,
		Financials:    financialScore,
		Sentiment:     sentimentScore,
		Leadership:    leadershipScore,
		TypeSentiment: typeSentimentScore,
	}
}

func toYahooSymbol(symbol string) string {
	if strings.Contains(symbol, ".") {
		return symbol
	}
	return symbol + ".TO"
}

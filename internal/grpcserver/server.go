package grpcserver

import (
	"context"
	"log/slog"
	"time"

	"github.com/example/stocker-evaluator/internal/analyzer"
	"github.com/example/stocker-evaluator/internal/finance"
	"github.com/example/stocker-evaluator/internal/leadership"
	"github.com/example/stocker-evaluator/internal/sentiment"
	"github.com/example/stocker-evaluator/internal/scores"
	"github.com/example/stocker-evaluator/internal/typesentiment"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	stockerv1 "github.com/example/stocker-evaluator/gen/stocker/v1"
)

const defaultPageSize = 50
const maxPageSize = 500

type Store interface {
	GetScores(ctx context.Context, symbol string) (*scores.ScoreSet, error)
	ListEvaluatedStocks(ctx context.Context) (map[string]struct{}, error)
	UpdateScore(ctx context.Context, req *UpdateReq) error
}

type UpdateReq struct {
	Symbol   string
	Category string
	Value    float64
}

type Server struct {
	stockerv1.UnimplementedEvaluatorServiceServer
<<<<<<< HEAD
	store      Store
=======
	repo       Store
>>>>>>> main
	finCli     *finance.Client
	sentEv     *sentiment.Evaluator
	leadEv     *leadership.Evaluator
	typeSentEv *typesentiment.Evaluator
	log        *slog.Logger
}

func New(store Store, finCli *finance.Client, sentEv *sentiment.Evaluator, leadEv *leadership.Evaluator, typeSentEv *typesentiment.Evaluator, log *slog.Logger) *Server {
	return &Server{store: store, finCli: finCli, sentEv: sentEv, leadEv: leadEv, typeSentEv: typeSentEv, log: log}
}

func (s *Server) GetScores(ctx context.Context, req *stockerv1.GetScoresRequest) (*stockerv1.GetScoresResponse, error) {
	if req.GetSymbol() == "" {
		return nil, status.Error(codes.InvalidArgument, "symbol is required")
	}

	score, err := s.store.GetScores(ctx, req.GetSymbol())
	if err != nil {
		s.log.Error("store GetScores failed", "symbol", req.GetSymbol(), "error", err)
		return nil, status.Code(err).String() == codes.NotFound.String() ? status.Errorf(codes.NotFound, "no evaluation found for symbol %q", req.GetSymbol()) : status.Error(codes.Internal, "internal error")
	}
	if score == nil {
		return nil, status.Errorf(codes.NotFound, "no scores for symbol %q", req.GetSymbol())
	}

	return &stockerv1.GetScoresResponse{Scores: scoresToProto(score)}, nil
}

func (s *Server) ListScoredStocks(ctx context.Context, req *stockerv1.ListScoredStocksRequest) (*stockerv1.ListScoredStocksResponse, error) {
	pageSize := int(req.GetPageSize())
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	allScores, err := s.listAllScores(ctx)
	if err != nil {
		s.log.Error("ListScoredStocks failed", "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}

	var orderExpr string
	switch sort := req.GetSortBy().(type) {
	case *stockerv1.ListScoredStocksRequest_Metric:
		orderExpr = metricToColumn(sort.Metric)
	case *stockerv1.ListScoredStocksRequest_Weights:
		w := sort.Weights
		orderExpr = "" // composite — sorted below
	default:
		orderExpr = "financials"
	}

	if orderExpr != "" {
		sortBySingleField(allScores, orderExpr, req.GetDescending())
		scores := paginateScores(allScores, req.GetPageToken(), pageSize)
		resp := &stockerv1.ListScoredStocksResponse{
			Scores:     make([]*stockerv1.ScoreSet, 0, len(scores)),
			TotalCount: int32(len(allScores)),
		}
		for i := range scores {
			resp.Scores = append(resp.Scores, scoresToProto(&scores[i]))
		}
		if len(scores) == pageSize {
			resp.NextPageToken = scores[len(scores)-1].Symbol
		}
		return resp, nil
	}

	w := req.GetWeights()
	sortByComposite(allScores, w.GetFinancials(), w.GetSentiment(), w.GetLeadership(), w.GetTypeSentiment(), w.GetGrowthMomentum(), w.GetValuationFairness(), req.GetDescending())
	scores := paginateScores(allScores, req.GetPageToken(), pageSize)
	resp := &stockerv1.ListScoredStocksResponse{
		Scores:     make([]*stockerv1.ScoreSet, 0, len(scores)),
		TotalCount: int32(len(allScores)),
	}
	for i := range scores {
		resp.Scores = append(resp.Scores, scoresToProto(&scores[i]))
	}
	if len(scores) == pageSize {
		resp.NextPageToken = scores[len(scores)-1].Symbol
	}
	return resp, nil
}

func metricToColumn(m stockerv1.ScoreMetric) string {
	switch m {
	case stockerv1.ScoreMetric_SCORE_METRIC_FINANCIALS:
		return "financials"
	case stockerv1.ScoreMetric_SCORE_METRIC_GROWTH_MOMENTUM:
		return "growth_momentum"
	case stockerv1.ScoreMetric_SCORE_METRIC_SENTIMENT:
		return "sentiment"
	case stockerv1.ScoreMetric_SCORE_METRIC_LEADERSHIP:
		return "leadership"
	case stockerv1.ScoreMetric_SCORE_METRIC_TYPE_SENTIMENT:
		return "type_sentiment"
	case stockerv1.ScoreMetric_SCORE_METRIC_VALUATION_FAIRNESS:
		return "valuation_fairness"
	default:
		return ""
	}
}

func sortBySingleField(scores []scores.ScoreSet, field string, desc bool) {
	s := sort.SliceStable
	if desc {
		s = func(x func(i, j int) bool) func(int, int) bool {
			return func(i, j int) bool { return x(j, i) }
		}
	}
	switch field {
	case "financials":
		s(scores)(i, j) by financials
	default:
		s(scores)(i, j) by field
	}
}

func paginateScores(scores []scores.ScoreSet, token string, pageSize int) []scores.ScoreSet {
	start := 0
	if token != "" {
		for i, s := range scores {
			if s.Symbol == token {
				start = i + 1
				break
			}
		}
	}
	end := start + pageSize
	if end > len(scores) {
		end = len(scores)
	}
	return scores[start:end]
}

func (s *Server) EvaluateNow(ctx context.Context, req *stockerv1.EvaluateNowRequest) (*stockerv1.EvaluateNowResponse, error) {
	score := analyzer.Analyze(ctx, s.finCli, s.sentEv, s.leadEv, s.typeSentEv, "DUMMY", s.log)
	for cat, val := range scoreSetToCategories(&score) {
		if err := s.store.UpdateScore(ctx, &UpdateReq{Symbol: score.Symbol, Category: cat, Value: val}); err != nil {
			s.log.Error("EvaluateNow UpdateScore failed", "symbol", score.Symbol, "category", cat, "error", err)
		}
	}
	return &stockerv1.EvaluateNowResponse{Scores: scoresToProto(&score)}, nil
}

func scoreSetToCategories(s *scores.ScoreSet) map[string]float64 {
	return map[string]float64{
		"financials":         s.Financials,
		"growth_momentum":    s.GrowthMomentum,
		"sentiment":          s.Sentiment,
		"leadership":         s.Leadership,
		"type_sentiment":     s.TypeSentiment,
		"valuation_fairness": s.ValuationFairness,
	}
}

func scoresToProto(s *scores.ScoreSet) *stockerv1.ScoreSet {
	return &stockerv1.ScoreSet{
		Symbol:        s.Symbol,
		Financials:    s.Financials,
		Sentiment:     s.Sentiment,
		Leadership:    s.Leadership,
		TypeSentiment: s.TypeSentiment,
		EvaluatedAt:   timestamppb.New(s.EvaluatedAt),
	}
}

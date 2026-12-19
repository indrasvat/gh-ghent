package cli

import (
	"testing"
	"time"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

func IsMergeReady(threads *domain.CommentsResult, checks *domain.ChecksResult, reviews []domain.Review, solo bool) bool {
	return len(domain.MergeBlockers(threads, checks, reviews, domain.MergeInfo{}, nil, solo)) == 0
}

func TestSupersededReviewDoesNotBlockMerge(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	reviews := []domain.Review{
		{Author: "reviewer", State: domain.ReviewApproved, SubmittedAt: start.Add(time.Hour)},
		{Author: "reviewer", State: domain.ReviewCommented, SubmittedAt: start.Add(2 * time.Hour)},
		{Author: "reviewer", State: domain.ReviewChangesRequested, IsStale: true, SubmittedAt: start},
	}
	if !IsMergeReady(nil, nil, reviews, false) || len(staleBlockingReviews(reviews)) != 0 {
		t.Fatal("superseded change request still blocks the PR or is eligible for dismissal")
	}
}

func TestStatusVerdictBlocksTimedOutReview(t *testing.T) {
	checks := &domain.ChecksResult{HeadSHA: "head", OverallStatus: domain.StatusPass}
	info := domain.MergeInfo{HeadSHA: "head", MergeState: "CLEAN", ReviewDecision: "APPROVED"}
	blockers := domain.MergeBlockers(nil, checks, nil, info, &domain.ReviewMonitor{Phase: domain.ReviewPhaseTimeout}, false)
	if len(blockers) != 1 || blockers[0] != "review_pending" {
		t.Fatalf("blockers = %v, want review_pending", blockers)
	}
}

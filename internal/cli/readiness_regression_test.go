package cli

import (
	"testing"
	"time"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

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

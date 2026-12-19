package github

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/indrasvat/gh-ghent/internal/domain"
	"github.com/indrasvat/gh-ghent/internal/formatter"
)

func TestChecksIncludeCommitStatuses(t *testing.T) {
	routes := map[string]fakeResponse{
		fbPR:     {200, `{"head":{"sha":"` + fbSHA + `"}}`},
		fbChecks: {200, `{"total_count":1,"check_runs":[{"id":1,"name":"CI","status":"completed","conclusion":"success"}]}`},
		fbStatus: {200, `{"total_count":2,"statuses":[{"id":2,"context":"CodeRabbit","state":"pending"},{"id":3,"context":"deploy","state":"failure"}]}`},
	}
	c, _ := newFakeClient(t, routes)
	result, err := c.FetchChecks(context.Background(), "o", "r", 1)
	if err != nil {
		t.Fatal(err)
	}
	if result.PassCount != 1 || result.PendingCount != 1 || result.FailCount != 1 {
		t.Fatalf("check counts pass/pending/fail = %d/%d/%d, want 1/1/1", result.PassCount, result.PendingCount, result.FailCount)
	}
	result, err = c.FetchChecksBeforeReview(context.Background(), "o", "r", 1)
	if err != nil {
		t.Fatal(err)
	}
	if result.PassCount != 1 || result.PendingCount != 0 || result.FailCount != 1 {
		t.Fatalf("CI-phase counts pass/pending/fail = %d/%d/%d, want 1/0/1", result.PassCount, result.PendingCount, result.FailCount)
	}
}

func TestProbeCodexCompletion(t *testing.T) {
	body, err := os.ReadFile("../../testdata/graphql/pr_codex_state.json")
	if err != nil {
		t.Fatal(err)
	}
	const oldSHA = "abbdc99f24a5c0ce0e052ebb11499fe9aec0d34d"
	const currentSHA = "794836ff1b8f44d0108a3e3af4f404e24ee37482"
	current := strings.ReplaceAll(string(body), oldSHA, currentSHA)
	for _, tt := range []struct {
		name       string
		body       string
		fastSettle bool
	}{
		{"stale", string(body), false},
		{"completed", current, true},
		{"running", strings.ReplaceAll(current, "completed", "running"), false},
		{"held", strings.ReplaceAll(current, "completed", "held"), false},
		{"linked", strings.ReplaceAll(current, "completed", "linked"), false},
		{"malformed", strings.ReplaceAll(current, "code_review", "unknown_key"), false},
		{"marker absent", strings.ReplaceAll(current, "codex-review-state:v1", "unrelated"), true},
		{"CodeRabbit pending", strings.Replace(current, `"comments":`, `"commits":{"nodes":[{"commit":{"oid":"`+currentSHA+`","status":{"context":{"state":"PENDING"}}}}]},"comments":`, 1), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newFakeClient(t, map[string]fakeResponse{"graphql": {200, tt.body}})
			snap, err := c.ProbeActivity(context.Background(), "o", "r", 1)
			if err != nil {
				t.Fatal(err)
			}
			if got := CanFastSettleReview(snap); got != tt.fastSettle {
				t.Fatalf("fast settle = %v, want %v; reviewer state: %+v", got, tt.fastSettle, snap.Reviewers)
			}
			if !tt.fastSettle && snap.PRReviewSignal != domain.PRReviewSignalReviewing {
				t.Fatalf("review signal = %q, want reviewing", snap.PRReviewSignal)
			}
		})
	}
}

func TestPendingReviewerTimesOutWithoutSettling(t *testing.T) {
	snap := &domain.ActivitySnapshot{
		HeadSHA: "head", ThreadCount: 1, ThreadIDs: []string{"thread"},
		PRReviewSignal: domain.PRReviewSignalReviewing,
		Reviewers:      []domain.ReviewerState{{Bot: "coderabbit", Status: "pending"}},
	}
	cfg := DefaultReviewWatchConfig()
	cfg.HardTimeout = 5 * time.Second
	cfg.PollInterval = time.Nanosecond
	cfg.DebounceWindow = time.Second
	clock := &fakeReviewClock{now: time.Now(), step: time.Second}
	result, err := watchReviewsWithProbe(context.Background(), &bytes.Buffer{}, &formatter.JSONFormatter{},
		"o", "r", 1, "head", "", cfg, clock.Now, scriptedProbe([]*domain.ActivitySnapshot{snap}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if result.Settlement.Phase != domain.ReviewPhaseTimeout ||
		len(result.Settlement.Reviewers) != 1 || result.Settlement.Reviewers[0] != snap.Reviewers[0] {
		t.Fatalf("monitor = %+v, want timeout with pending reviewer", result.Settlement)
	}
}

func TestFetchReviewsRetriesUnknownMergeState(t *testing.T) {
	c, transport := newFakeClient(t, map[string]fakeResponse{
		"graphql": {200, `{"data":{"repository":{"pullRequest":{"state":"OPEN","mergeable":"UNKNOWN","mergeStateStatus":"UNKNOWN","headRefOid":"head"}}}}`},
	})
	if _, err := c.FetchReviews(context.Background(), "o", "r", 1); err != nil {
		t.Fatal(err)
	}
	if got := len(transport.calls); got != 2 {
		t.Fatalf("review queries = %d, want an initial query and one retry", got)
	}
}

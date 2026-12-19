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

func TestCommitStatusesDeniedKeepsCheckRuns(t *testing.T) {
	c, _ := newFakeClient(t, map[string]fakeResponse{
		fbPR:     {200, `{"head":{"sha":"` + fbSHA + `"}}`},
		fbChecks: {200, `{"total_count":1,"check_runs":[{"id":1,"name":"CI","status":"completed","conclusion":"success"}]}`},
		fbStatus: {403, denied403},
	})
	checks, err := c.FetchChecks(context.Background(), "o", "r", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks.Checks) != 1 || checks.PassCount != 1 || !strings.Contains(checks.Fallback, "commit statuses") {
		t.Fatalf("expected readable checks with an incomplete result, got %+v", checks)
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
	if _, _, err := c.FetchPRReviews(context.Background(), "o", "r", 1); err != nil {
		t.Fatal(err)
	}
	if got := len(transport.calls); got != 2 {
		t.Fatalf("review queries = %d, want an initial query and one retry", got)
	}
}

func TestBehindPolicyDenialPreservesReviews(t *testing.T) {
	c, transport := newFakeClient(t, map[string]fakeResponse{
		"graphql":                       {200, `{"data":{"repository":{"pullRequest":{"state":"OPEN","mergeable":"MERGEABLE","mergeStateStatus":"BEHIND","baseRefName":"main","headRefOid":"head","reviews":{"nodes":[{"id":"review","state":"APPROVED"}]}}}}}`},
		"repos/o/r/rules/branches/main": {403, denied403},
	})
	reviews, info, err := c.FetchPRReviews(context.Background(), "o", "r", 1)
	if err != nil || len(reviews) != 1 || !info.BasePolicyUnknown || info.MergeState != "BEHIND" {
		t.Fatalf("got reviews %v, merge info %+v, error %v", reviews, info, err)
	}
	if _, err := c.FetchReviews(context.Background(), "o", "r", 1); err != nil {
		t.Fatal(err)
	}
	if got := len(transport.calls); got != 3 {
		t.Fatalf("requests = %d, want 2 for status and 1 for dismiss", got)
	}
}

func TestBehindReadsStrictBranchPolicy(t *testing.T) {
	const behind = `{"data":{"repository":{"pullRequest":{"state":"OPEN","mergeStateStatus":"BEHIND","baseRefName":"main","headRefOid":"head"},"ref":{"branchProtectionRule":{"requiresStatusChecks":true,"requiresStrictStatusChecks":STRICT}}}}}`
	tests := []struct {
		name    string
		classic string
		rules   string
		strict  bool
	}{
		{"loose", "false", "[]", false},
		{"classic", "true", "[]", true},
		{"ruleset", "false", `[{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,"required_status_checks":[{"context":"ci"}]}}]`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newFakeClient(t, map[string]fakeResponse{
				"graphql":                       {200, strings.Replace(behind, "STRICT", tt.classic, 1)},
				"repos/o/r/rules/branches/main": {200, tt.rules},
			})
			_, info, err := c.FetchPRReviews(context.Background(), "o", "r", 1)
			if err != nil || info.BasePolicyUnknown || info.RequiresUpToDate != tt.strict {
				t.Fatalf("got merge info %+v, error %v, want strict=%v", info, err, tt.strict)
			}
		})
	}
}

func TestReviewPaginationRestartsOnHeadChange(t *testing.T) {
	c, transport := newFakeClient(t, nil)
	transport.graphQLReplies = []fakeResponse{
		{200, `{"data":{"repository":{"pullRequest":{"headRefOid":"old","reviews":{"nodes":[{"id":"old-page"}],"pageInfo":{"hasNextPage":true,"endCursor":"old-cursor"}}}}}}`},
		{200, `{"data":{"repository":{"pullRequest":{"headRefOid":"new","reviews":{"nodes":[{"id":"new-review","state":"CHANGES_REQUESTED","commit":{"oid":"new"}}]}}}}}`},
		{200, `{"data":{"repository":{"pullRequest":{"headRefOid":"new","reviews":{"nodes":[{"id":"new-review","state":"CHANGES_REQUESTED","commit":{"oid":"new"}}]}}}}}`},
	}
	reviews, err := c.FetchReviews(context.Background(), "o", "r", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 || reviews[0].ID != "new-review" || reviews[0].IsStale {
		t.Fatalf("want one fresh review after discarding the mixed pages, got %+v", reviews)
	}
}

func TestBranchRulesFindStrictRuleOnLaterPage(t *testing.T) {
	const path = "repos/o/r/rules/branches/main"
	const strictRule = `[{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,"required_status_checks":[{"context":"ci"}]}}]`
	c, _ := newFakeClient(t, map[string]fakeResponse{
		path:             {200, "[" + strings.Repeat(`{"type":"deletion"},`, 29) + `{"type":"deletion"}]`},
		path + "?page=2": {200, strictRule},
	})
	strict, err := c.rulesRequireUpToDate(context.Background(), "o", "r", "main")
	if err != nil || !strict {
		t.Fatalf("strict = %v, error = %v, want strict rule from second page", strict, err)
	}
}

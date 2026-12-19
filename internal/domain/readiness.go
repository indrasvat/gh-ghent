package domain

import "strings"

// MergeInfo captures GitHub's assessment for the head returned with PR reviews.
type MergeInfo struct {
	HeadSHA           string
	State             string
	IsDraft           bool
	Mergeable         string
	MergeState        string
	ReviewDecision    string
	RequiresUpToDate  bool
	BasePolicyUnknown bool
}

// LatestDecisiveReviews keeps the latest non-comment review from each reviewer.
// A dismissal supersedes the reviewer's earlier decision; a pending review has
// not been submitted yet. Keep reviews by deleted users independent.
func LatestDecisiveReviews(reviews []Review) []Review {
	latest := make([]Review, 0, len(reviews))
	positions := make(map[string]int)
	for _, review := range reviews {
		if review.State == ReviewCommented || review.State == ReviewPending {
			continue
		}
		login := strings.ToLower(review.Author)
		if i, ok := positions[login]; ok {
			if !review.SubmittedAt.Before(latest[i].SubmittedAt) {
				latest[i] = review
			}
			continue
		}
		if login != "" {
			positions[login] = len(latest)
		}
		latest = append(latest, review)
	}
	return latest
}

func MergeBlockers(threads *CommentsResult, checks *ChecksResult, reviews []Review, info MergeInfo, monitor *ReviewMonitor, solo bool) []string {
	blockers := make([]string, 0)
	if threads != nil && threads.UnresolvedCount > 0 {
		blockers = append(blockers, "unresolved_threads")
	}
	if checks != nil {
		switch checks.OverallStatus {
		case StatusFail:
			blockers = append(blockers, "checks_failed")
		case StatusPending:
			blockers = append(blockers, "checks_pending")
		case StatusPass:
		default:
			blockers = append(blockers, "checks_unknown")
		}
		if checks.Fallback != "" {
			blockers = append(blockers, "checks_incomplete")
		}
		if info.HeadSHA != "" && checks.HeadSHA != "" && info.HeadSHA != checks.HeadSHA {
			blockers = append(blockers, "head_changed")
		}
	}

	changesRequested := info.ReviewDecision == string(ReviewChangesRequested)
	approved := info.ReviewDecision == string(ReviewApproved)
	for _, review := range LatestDecisiveReviews(reviews) {
		changesRequested = changesRequested || review.State == ReviewChangesRequested
		approved = approved || review.State == ReviewApproved
	}
	switch {
	case changesRequested:
		blockers = append(blockers, "changes_requested")
	case info.ReviewDecision == "REVIEW_REQUIRED" || (reviews != nil && !solo && !approved):
		blockers = append(blockers, "approval_required")
	}

	switch info.State {
	case "CLOSED":
		blockers = append(blockers, "closed")
	case "MERGED":
		blockers = append(blockers, "merged")
	}
	if info.IsDraft || info.MergeState == "DRAFT" {
		blockers = append(blockers, "draft")
	}
	switch {
	case info.Mergeable == "CONFLICTING" || info.MergeState == "DIRTY":
		blockers = append(blockers, "conflicts")
	case info.MergeState == "UNKNOWN" || info.Mergeable == "UNKNOWN":
		blockers = append(blockers, "merge_state_unknown")
	case info.MergeState == "BEHIND" && info.RequiresUpToDate:
		blockers = append(blockers, "branch_behind")
	case info.BasePolicyUnknown:
		blockers = append(blockers, "base_policy_unknown")
	case info.MergeState == "BLOCKED" && len(blockers) == 0:
		blockers = append(blockers, "github_blocked")
	}
	if monitor != nil && monitor.Phase == ReviewPhaseTimeout {
		blockers = append(blockers, "review_pending")
	}
	return blockers
}

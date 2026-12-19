package domain

import (
	"slices"
	"testing"
)

func TestGitHubMergeBlockers(t *testing.T) {
	tests := []struct {
		name string
		info MergeInfo
		want []string
	}{
		{"draft", MergeInfo{State: "OPEN", IsDraft: true}, []string{"draft"}},
		{"conflicts", MergeInfo{MergeState: "DIRTY"}, []string{"conflicts"}},
		{"closed", MergeInfo{State: "CLOSED"}, []string{"closed"}},
		{"merged", MergeInfo{State: "MERGED"}, []string{"merged"}},
		{"policy blocked", MergeInfo{MergeState: "BLOCKED"}, []string{"github_blocked"}},
		{"GitHub requires approval in solo mode", MergeInfo{MergeState: "BLOCKED", ReviewDecision: "REVIEW_REQUIRED"}, []string{"approval_required"}},
		{"GitHub requests changes", MergeInfo{ReviewDecision: "CHANGES_REQUESTED"}, []string{"changes_requested"}},
		{"unknown", MergeInfo{MergeState: "UNKNOWN"}, []string{"merge_state_unknown"}},
		{"non-strict behind", MergeInfo{MergeState: "BEHIND"}, nil},
		{"strict behind", MergeInfo{MergeState: "BEHIND", RequiresUpToDate: true}, []string{"branch_behind"}},
		{"unreadable branch policy", MergeInfo{MergeState: "BEHIND", BasePolicyUnknown: true}, []string{"base_policy_unknown"}},
		{"different heads", MergeInfo{HeadSHA: "old"}, []string{"head_changed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checks := &ChecksResult{HeadSHA: "head", OverallStatus: StatusPass}
			if got := MergeBlockers(nil, checks, nil, tt.info, nil, true); !slices.Equal(got, tt.want) {
				t.Errorf("blockers = %v, want %v", got, tt.want)
			}
		})
	}
}

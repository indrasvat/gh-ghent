package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

func sendKey(app App, key string) App {
	model, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return model.(App)
}

func sendSpecialKey(app App, keyType tea.KeyType) App {
	model, _ := app.Update(tea.KeyMsg{Type: keyType})
	return model.(App)
}

func sendWindowSize(app App, w, h int) App {
	model, _ := app.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return model.(App)
}

func TestNewApp(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	if app.ActiveView() != ViewCommentsList {
		t.Errorf("expected ViewCommentsList, got %v", app.ActiveView())
	}
	if app.Width() != 0 || app.Height() != 0 {
		t.Error("expected zero dimensions before WindowSizeMsg")
	}
}

func TestStatusInvalidatesSettlementWhenEitherRefreshedHeadChanges(t *testing.T) {
	for _, msg := range []tea.Msg{
		checksLoadedMsg{result: &domain.ChecksResult{HeadSHA: "new", OverallStatus: domain.StatusPass}},
		reviewsLoadedMsg{mergeInfo: domain.MergeInfo{HeadSHA: "new", MergeState: "CLEAN"}},
	} {
		t.Run(fmt.Sprintf("%T", msg), func(t *testing.T) {
			app := NewApp("o/r", 1, ViewWatch)
			app.SetSolo(true)
			app.watcher.initialHeadSHA = "old"
			app.watcher.statusTransition = true
			_, done := app.watcher.finishReviewWait(domain.ReviewPhaseSettled, time.Now())
			next, _ := app.Update(done())
			app = next.(App)
			next, _ = app.Update(msg)
			app = next.(App)
			if app.status.reviewMonitor != nil || app.status.isMergeReady() {
				t.Fatal("settlement for the old head survived the final refresh")
			}
			if got := app.status.renderContent(); !strings.Contains(got, "head changed") {
				t.Fatal("dashboard did not explain why the old settlement was invalidated")
			}
		})
	}
}

func TestWindowSizeMsg(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app = sendWindowSize(app, 120, 40)
	if app.Width() != 120 {
		t.Errorf("expected width 120, got %d", app.Width())
	}
	if app.Height() != 40 {
		t.Errorf("expected height 40, got %d", app.Height())
	}
}

func TestWindowSizeMsgPropagatesAllSubModels(t *testing.T) {
	// When sub-models are added, this test should verify propagation.
	// For now, verify dimensions are stored on the root model from any view.
	views := []View{ViewCommentsList, ViewChecksList, ViewResolve, ViewStatus}
	for _, v := range views {
		app := NewApp("owner/repo", 42, v)
		app = sendWindowSize(app, 80, 24)
		if app.Width() != 80 || app.Height() != 24 {
			t.Errorf("view %v: expected 80x24, got %dx%d", v, app.Width(), app.Height())
		}
	}
}

func TestTabCyclesViews(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)

	// Tab: comments → checks
	app = sendSpecialKey(app, tea.KeyTab)
	if app.ActiveView() != ViewChecksList {
		t.Errorf("expected ViewChecksList after Tab, got %v", app.ActiveView())
	}

	// Tab: checks → comments (wraps)
	app = sendSpecialKey(app, tea.KeyTab)
	if app.ActiveView() != ViewCommentsList {
		t.Errorf("expected ViewCommentsList after second Tab, got %v", app.ActiveView())
	}
}

func TestShiftTabCyclesReverse(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)

	// Shift+Tab: comments → checks (reverse wraps)
	app = sendSpecialKey(app, tea.KeyShiftTab)
	if app.ActiveView() != ViewChecksList {
		t.Errorf("expected ViewChecksList after Shift+Tab, got %v", app.ActiveView())
	}

	// Shift+Tab: checks → comments
	app = sendSpecialKey(app, tea.KeyShiftTab)
	if app.ActiveView() != ViewCommentsList {
		t.Errorf("expected ViewCommentsList after second Shift+Tab, got %v", app.ActiveView())
	}
}

func TestEnterDrillsIntoDetail(t *testing.T) {
	// Comments list: Enter goes through sub-model → selectThreadMsg.
	// Need thread data so the sub-model has something to select.
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			{ID: "t1", Path: "file.go", Line: 10, Comments: []domain.Comment{{Author: "alice", Body: "fix this"}}},
		},
		UnresolvedCount: 1,
	})
	app = sendWindowSize(app, 80, 24)

	// Enter on the comments list sub-model returns a selectThreadMsg cmd.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		// Execute the command to get the selectThreadMsg.
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}
	if app.ActiveView() != ViewCommentsExpand {
		t.Errorf("Enter from comments list: expected ViewCommentsExpand, got %v", app.ActiveView())
	}

	// Checks list: Enter goes through sub-model → selectCheckMsg.
	app2 := NewApp("owner/repo", 42, ViewChecksList)
	app2.SetChecks(&domain.ChecksResult{
		Checks: []domain.CheckRun{
			{ID: 1, Name: "build", Status: "completed", Conclusion: "success"},
		},
		PassCount: 1,
	})
	app2 = sendWindowSize(app2, 80, 24)
	model2, cmd2 := app2.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app2 = model2.(App)
	if cmd2 != nil {
		msg2 := cmd2()
		model2, _ = app2.Update(msg2)
		app2 = model2.(App)
	}
	if app2.ActiveView() != ViewChecksLog {
		t.Errorf("Enter from checks: expected ViewChecksLog, got %v", app2.ActiveView())
	}
}

func TestEscReturnsToList(t *testing.T) {
	tests := []struct {
		start    View
		expected View
	}{
		{ViewCommentsExpand, ViewCommentsList},
		{ViewChecksLog, ViewChecksList},
	}
	for _, tt := range tests {
		app := NewApp("owner/repo", 42, tt.start)
		app = sendSpecialKey(app, tea.KeyEscape)
		if app.ActiveView() != tt.expected {
			t.Errorf("Esc from %v: expected %v, got %v", tt.start, tt.expected, app.ActiveView())
		}
	}
}

func TestQuitSendsQuitCmd(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Error("expected tea.Quit command on 'q', got nil")
	}
}

func TestStatusShortcuts(t *testing.T) {
	tests := []struct {
		key      string
		expected View
	}{
		{"c", ViewCommentsList},
		{"k", ViewChecksList},
		{"r", ViewResolve},
	}
	for _, tt := range tests {
		app := NewApp("owner/repo", 42, ViewStatus)
		app = sendKey(app, tt.key)
		if app.ActiveView() != tt.expected {
			t.Errorf("key %q from Status: expected %v, got %v", tt.key, tt.expected, app.ActiveView())
		}
	}
}

func TestEscFromStatusReturnsToPrevView(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	// Simulate navigating to status via c from status... instead, set directly
	app.activeView = ViewStatus
	app.prevView = ViewCommentsList
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewCommentsList {
		t.Errorf("expected ViewCommentsList after Esc from Status, got %v", app.ActiveView())
	}
}

func TestEscFromResolveReturnsToPrevView(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.activeView = ViewResolve
	app.prevView = ViewChecksList
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewChecksList {
		t.Errorf("expected ViewChecksList after Esc from Resolve, got %v", app.ActiveView())
	}
}

func TestTabFromDetailGoesToNextTopLevel(t *testing.T) {
	// If you're in comments-expand and press Tab, should go to checks list.
	// Start directly in CommentsExpand to avoid needing sub-model Enter flow.
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.activeView = ViewCommentsExpand
	if app.ActiveView() != ViewCommentsExpand {
		t.Fatalf("expected ViewCommentsExpand, got %v", app.ActiveView())
	}
	app = sendSpecialKey(app, tea.KeyTab)
	if app.ActiveView() != ViewChecksList {
		t.Errorf("Tab from CommentsExpand: expected ViewChecksList, got %v", app.ActiveView())
	}
}

func TestViewRenders(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app = sendWindowSize(app, 80, 24)

	output := app.View()
	if output == "" {
		t.Error("expected non-empty View output")
	}
	// Status bar should contain "ghent"
	if !strings.Contains(output, "ghent") {
		t.Error("missing 'ghent' in status bar")
	}
	// Should contain comments list content (empty list message or threads)
	if !strings.Contains(output, "No review threads") {
		t.Error("missing empty comments list message")
	}
}

func TestViewRendersEmpty(t *testing.T) {
	// Before WindowSizeMsg, View should return empty (no crash).
	app := NewApp("owner/repo", 42, ViewCommentsList)
	output := app.View()
	if output != "" {
		t.Errorf("expected empty View before WindowSizeMsg, got %q", output)
	}
}

func TestStatusBarShowsCommentCounts(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		UnresolvedCount: 5,
		ResolvedCount:   2,
	})
	app = sendWindowSize(app, 120, 40)
	output := app.View()
	if !strings.Contains(output, "5 unresolved") {
		t.Error("missing unresolved count in status bar")
	}
	if !strings.Contains(output, "2 resolved") {
		t.Error("missing resolved count in status bar")
	}
}

func TestStatusBarShowsCheckCounts(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewChecksList)
	app.SetChecks(&domain.ChecksResult{
		HeadSHA:   "abc1234567890",
		PassCount: 4,
		FailCount: 1,
	})
	app = sendWindowSize(app, 120, 40)
	output := app.View()
	if !strings.Contains(output, "abc1234") {
		t.Error("missing HEAD SHA in status bar")
	}
	if !strings.Contains(output, "4 passed") {
		t.Error("missing pass count in status bar")
	}
	if !strings.Contains(output, "1 failed") {
		t.Error("missing fail count in status bar")
	}
}

func TestHelpBarChangesPerView(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app = sendWindowSize(app, 120, 40)

	commentsOutput := app.View()

	app = sendSpecialKey(app, tea.KeyTab)
	checksOutput := app.View()

	// Comments help should contain "expand" (enter → expand)
	if !strings.Contains(commentsOutput, "expand") {
		t.Error("missing 'expand' in comments help bar")
	}
	// Checks help should contain "view logs"
	if !strings.Contains(checksOutput, "view logs") {
		t.Error("missing 'view logs' in checks help bar")
	}
}

func TestViewStringValues(t *testing.T) {
	tests := []struct {
		view     View
		expected string
	}{
		{ViewCommentsList, "comments"},
		{ViewCommentsExpand, "comments-expand"},
		{ViewChecksList, "checks"},
		{ViewChecksLog, "checks-log"},
		{ViewResolve, "resolve"},
		{ViewStatus, "status"},
		{ViewWatch, "watch"},
		{View(99), "unknown"},
	}
	for _, tt := range tests {
		if got := tt.view.String(); got != tt.expected {
			t.Errorf("View(%d).String() = %q, want %q", tt.view, got, tt.expected)
		}
	}
}

func TestSetData(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)

	app.SetComments(&domain.CommentsResult{UnresolvedCount: 3})
	if app.comments == nil || app.comments.UnresolvedCount != 3 {
		t.Error("SetComments failed")
	}

	app.SetChecks(&domain.ChecksResult{PassCount: 5})
	if app.checks == nil || app.checks.PassCount != 5 {
		t.Error("SetChecks failed")
	}

	app.SetReviews([]domain.Review{{Author: "alice"}})
	if len(app.reviews) != 1 || app.reviews[0].Author != "alice" {
		t.Error("SetReviews failed")
	}
}

func TestEnterFromNonListViewIsNoOp(t *testing.T) {
	// Enter from status/resolve should not change view.
	for _, v := range []View{ViewStatus, ViewResolve, ViewWatch} {
		app := NewApp("owner/repo", 42, v)
		app = sendSpecialKey(app, tea.KeyEnter)
		if app.ActiveView() != v {
			t.Errorf("Enter from %v should be no-op, got %v", v, app.ActiveView())
		}
	}
}

func TestEscFromTopLevelIsNoOp(t *testing.T) {
	for _, v := range []View{ViewCommentsList, ViewChecksList} {
		app := NewApp("owner/repo", 42, v)
		app = sendSpecialKey(app, tea.KeyEscape)
		if app.ActiveView() != v {
			t.Errorf("Esc from %v should be no-op, got %v", v, app.ActiveView())
		}
	}
}

func TestEscFromCommentsListReturnsToPrevView(t *testing.T) {
	// Simulate: status → 'c' → comments list → Esc → back to status.
	app := NewApp("owner/repo", 42, ViewStatus)
	app = sendKey(app, "c")
	if app.ActiveView() != ViewCommentsList {
		t.Fatalf("expected ViewCommentsList after 'c', got %v", app.ActiveView())
	}
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewStatus {
		t.Errorf("Esc from comments list: expected ViewStatus, got %v", app.ActiveView())
	}
}

func TestEscFromChecksListReturnsToPrevView(t *testing.T) {
	// Simulate: status → 'k' → checks list → Esc → back to status.
	app := NewApp("owner/repo", 42, ViewStatus)
	app = sendKey(app, "k")
	if app.ActiveView() != ViewChecksList {
		t.Fatalf("expected ViewChecksList after 'k', got %v", app.ActiveView())
	}
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewStatus {
		t.Errorf("Esc from checks list: expected ViewStatus, got %v", app.ActiveView())
	}
}

func TestEscRoundTripFromStatus(t *testing.T) {
	// Full round-trip: status → c → esc → status → k → esc → status.
	app := NewApp("owner/repo", 42, ViewStatus)

	// status → comments → back
	app = sendKey(app, "c")
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewStatus {
		t.Fatalf("first round-trip: expected ViewStatus, got %v", app.ActiveView())
	}

	// status → checks → back
	app = sendKey(app, "k")
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewStatus {
		t.Errorf("second round-trip: expected ViewStatus, got %v", app.ActiveView())
	}
}

func TestFormatCount(t *testing.T) {
	tests := []struct {
		n     int
		label string
		want  string
	}{
		{5, "unresolved", "5 unresolved"},
		{1, "passed", "1 passed"},
		{0, "failed", "0 failed"},
		{12, "checks", "12 checks"},
	}
	for _, tt := range tests {
		got := formatCount(tt.n, tt.label)
		if got != tt.want {
			t.Errorf("formatCount(%d, %q) = %q, want %q", tt.n, tt.label, got, tt.want)
		}
	}
}

func TestStatusBarShowsThreadCount(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			{ID: "t1", Path: "a.go", Line: 10, Comments: []domain.Comment{{Author: "alice", Body: "fix"}}},
			{ID: "t2", Path: "b.go", Line: 20, Comments: []domain.Comment{{Author: "bob", Body: "nit"}}},
		},
		UnresolvedCount: 2,
	})
	app = sendWindowSize(app, 120, 40)

	// Enter to expand thread 0.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}
	if app.ActiveView() != ViewCommentsExpand {
		t.Fatalf("expected ViewCommentsExpand, got %v", app.ActiveView())
	}

	output := app.View()
	if !strings.Contains(output, "Thread 1 of 2") {
		t.Error("missing 'Thread 1 of 2' in expanded view status bar")
	}
}

func TestExpandedViewRendersContent(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			{
				ID: "t1", Path: "internal/api.go", Line: 42,
				Comments: []domain.Comment{
					{Author: "reviewer1", Body: "This needs error wrapping."},
					{Author: "you", Body: "Done!"},
				},
			},
		},
		UnresolvedCount: 1,
	})
	app = sendWindowSize(app, 120, 40)

	// Enter to expand.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}

	output := app.View()
	if !strings.Contains(output, "internal/api.go") {
		t.Error("missing file path in expanded view")
	}
	if !strings.Contains(output, ":42") {
		t.Error("missing line number in expanded view")
	}
	if !strings.Contains(output, "@reviewer1") {
		t.Error("missing author in expanded view")
	}
	if !strings.Contains(output, "error wrapping") {
		t.Error("missing comment body in expanded view")
	}
}

func TestEscFromExpandedReturnsToList(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			{ID: "t1", Path: "a.go", Line: 10, Comments: []domain.Comment{{Author: "alice", Body: "fix"}}},
		},
		UnresolvedCount: 1,
	})
	app = sendWindowSize(app, 120, 40)

	// Enter to expand.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}
	if app.ActiveView() != ViewCommentsExpand {
		t.Fatalf("expected expanded, got %v", app.ActiveView())
	}

	// Esc to return.
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewCommentsList {
		t.Errorf("expected ViewCommentsList after Esc, got %v", app.ActiveView())
	}
}

func TestEscFromResolveConfirmingCancelsNotSwitchesView(t *testing.T) {
	// Enter resolve from status (r key), so prevView = ViewStatus.
	app := NewApp("owner/repo", 42, ViewStatus)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			makeThread("PRRT_aaa", "main.go", 10, true),
		},
		UnresolvedCount: 1,
	})
	app = sendWindowSize(app, 100, 30)

	// Navigate to resolve via 'r' from status.
	app = sendKey(app, "r")
	if app.ActiveView() != ViewResolve {
		t.Fatalf("expected ViewResolve after 'r', got %v", app.ActiveView())
	}

	// Space to select thread.
	app = sendKey(app, " ")
	// Enter to start confirmation.
	app = sendSpecialKey(app, tea.KeyEnter)
	if app.resolve.state != resolveStateConfirming {
		t.Fatalf("expected confirming state, got %d", app.resolve.state)
	}

	// Esc should cancel confirmation, NOT switch view.
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewResolve {
		t.Errorf("Esc from confirming: expected ViewResolve, got %v", app.ActiveView())
	}
	if app.resolve.state != resolveStateBrowsing {
		t.Errorf("Esc from confirming: expected browsing state, got %d", app.resolve.state)
	}

	// Esc again (from browsing) should switch back to status.
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewStatus {
		t.Errorf("Esc from browsing: expected ViewStatus, got %v", app.ActiveView())
	}
}

func TestSetAsyncFetchMarksLoading(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.SetAsyncFetch(
		func() (*domain.CommentsResult, error) { return nil, nil },
		func() (*domain.ChecksResult, error) { return nil, nil },
		func() ([]domain.Review, domain.MergeInfo, error) { return nil, domain.MergeInfo{}, nil },
	)
	if !app.commentsLoading || !app.checksLoading || !app.reviewsLoading {
		t.Error("expected all loading flags to be true after SetAsyncFetch")
	}
	if !app.isLoading() {
		t.Error("expected isLoading() to be true")
	}
	if !app.status.loading {
		t.Error("expected status.loading to be true")
	}
}

func TestAsyncInitReturnsCommands(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.SetAsyncFetch(
		func() (*domain.CommentsResult, error) {
			return &domain.CommentsResult{UnresolvedCount: 3}, nil
		},
		func() (*domain.ChecksResult, error) {
			return &domain.ChecksResult{PassCount: 5}, nil
		},
		func() ([]domain.Review, domain.MergeInfo, error) {
			return []domain.Review{{Author: "alice", State: domain.ReviewApproved}}, domain.MergeInfo{}, nil
		},
	)

	cmd := app.Init()
	if cmd == nil {
		t.Fatal("expected Init() to return a command for async fetches")
	}
}

func TestAsyncLoadedMsgUpdatesData(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.commentsLoading = true
	app.checksLoading = true
	app.reviewsLoading = true
	app.status.loading = true
	app = sendWindowSize(app, 80, 24)

	// Simulate commentsLoadedMsg.
	model, _ := app.Update(commentsLoadedMsg{
		result: &domain.CommentsResult{UnresolvedCount: 2},
	})
	app = model.(App)
	if app.commentsLoading {
		t.Error("commentsLoading should be false after commentsLoadedMsg")
	}
	if app.comments == nil || app.comments.UnresolvedCount != 2 {
		t.Error("comments data not set after commentsLoadedMsg")
	}

	// Simulate checksLoadedMsg.
	model, _ = app.Update(checksLoadedMsg{
		result: &domain.ChecksResult{PassCount: 4},
	})
	app = model.(App)
	if app.checksLoading {
		t.Error("checksLoading should be false after checksLoadedMsg")
	}
	if app.checks == nil || app.checks.PassCount != 4 {
		t.Error("checks data not set after checksLoadedMsg")
	}

	// Simulate reviewsLoadedMsg.
	model, _ = app.Update(reviewsLoadedMsg{
		reviews: []domain.Review{{Author: "bob", State: domain.ReviewApproved}},
	})
	app = model.(App)
	if app.reviewsLoading {
		t.Error("reviewsLoading should be false after reviewsLoadedMsg")
	}
	if len(app.reviews) != 1 || app.reviews[0].Author != "bob" {
		t.Error("reviews data not set after reviewsLoadedMsg")
	}
	if app.isLoading() {
		t.Error("expected isLoading() to be false after all data loaded")
	}
	if app.status.loading {
		t.Error("expected status.loading to be false after all data loaded")
	}
}

func TestAsyncLoadErrorIsRecorded(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.commentsLoading = true
	app.status.loading = true

	model, _ := app.Update(commentsLoadedMsg{
		err: fmt.Errorf("network error"),
	})
	app = model.(App)
	if len(app.loadErrors) == 0 {
		t.Fatal("expected load error to be recorded")
	}
	if !strings.Contains(app.loadErrors[0], "network error") {
		t.Errorf("expected error message to contain 'network error', got %q", app.loadErrors[0])
	}
}

func TestAsyncLoadErrorSetsHasErrors(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.commentsLoading = true
	app.checksLoading = true
	app.reviewsLoading = true
	app.status.loading = true
	app = sendWindowSize(app, 80, 24)

	// Comments error → hasErrors.
	model, _ := app.Update(commentsLoadedMsg{err: fmt.Errorf("fail")})
	app = model.(App)
	if !app.status.hasErrors {
		t.Error("status.hasErrors should be true after comments load error")
	}

	// Checks error → hasErrors stays true.
	model, _ = app.Update(checksLoadedMsg{err: fmt.Errorf("fail")})
	app = model.(App)
	if !app.status.hasErrors {
		t.Error("status.hasErrors should remain true after checks load error")
	}

	// Reviews error → hasErrors stays true.
	model, _ = app.Update(reviewsLoadedMsg{err: fmt.Errorf("fail")})
	app = model.(App)
	if !app.status.hasErrors {
		t.Error("status.hasErrors should remain true after reviews load error")
	}

	// Merge readiness should be false despite no data blocking it otherwise.
	if app.status.isMergeReady() {
		t.Error("isMergeReady() should return false when hasErrors is true")
	}
}

func TestTruncateSHA(t *testing.T) {
	tests := []struct {
		sha  string
		want string
	}{
		{"abc1234567890", "abc1234"},
		{"short", "short"},
		{"", ""},
	}
	for _, tt := range tests {
		got := truncateSHA(tt.sha)
		if got != tt.want {
			t.Errorf("truncateSHA(%q) = %q, want %q", tt.sha, got, tt.want)
		}
	}
}

// ── Task 033: New keybinding tests ──────────────────────────────

func TestCommentsListRSwitchesToResolve(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			{ID: "t1", Path: "file.go", Line: 10, Comments: []domain.Comment{{Author: "alice", Body: "fix"}}},
		},
		UnresolvedCount: 1,
	})
	app = sendWindowSize(app, 80, 24)

	app = sendKey(app, "r")
	if app.ActiveView() != ViewResolve {
		t.Errorf("expected ViewResolve after 'r' from comments list, got %v", app.ActiveView())
	}
	if app.prevView != ViewCommentsList {
		t.Errorf("expected prevView=ViewCommentsList, got %v", app.prevView)
	}
}

func TestCommentsListRThenEscReturns(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app = sendWindowSize(app, 80, 24)

	// r → resolve, esc → back to comments list.
	app = sendKey(app, "r")
	if app.ActiveView() != ViewResolve {
		t.Fatalf("expected ViewResolve, got %v", app.ActiveView())
	}
	app = sendSpecialKey(app, tea.KeyEscape)
	if app.ActiveView() != ViewCommentsList {
		t.Errorf("expected ViewCommentsList after Esc from resolve, got %v", app.ActiveView())
	}
}

func TestExpandedRResolvesThread(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			makeThread("PRRT_aaa", "main.go", 10, true),
		},
		UnresolvedCount: 1,
	})

	// Set up resolveFunc that tracks calls.
	var resolvedID string
	app.resolveFunc = func(id string) error {
		resolvedID = id
		return nil
	}

	app = sendWindowSize(app, 120, 40)

	// Enter to expand.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}
	if app.ActiveView() != ViewCommentsExpand {
		t.Fatalf("expected ViewCommentsExpand, got %v", app.ActiveView())
	}

	// Press 'r' to resolve.
	model, cmd = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	app = model.(App)
	if cmd == nil {
		t.Fatal("expected a command from 'r' in expanded view, got nil")
	}

	// Execute the command.
	msg := cmd()
	rtm, ok := msg.(resolveThreadMsg)
	if !ok {
		t.Fatalf("expected resolveThreadMsg, got %T", msg)
	}
	if rtm.threadID != "PRRT_aaa" {
		t.Errorf("expected threadID 'PRRT_aaa', got %q", rtm.threadID)
	}
	if resolvedID != "PRRT_aaa" {
		t.Errorf("expected resolveFunc called with 'PRRT_aaa', got %q", resolvedID)
	}
}

func TestExpandedRNoResolveFuncNoOp(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			makeThread("PRRT_bbb", "main.go", 10, true),
		},
		UnresolvedCount: 1,
	})
	// No resolveFunc set.
	app = sendWindowSize(app, 120, 40)

	// Enter to expand.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}

	// Press 'r' — should be no-op since resolveFunc is nil.
	_, cmd = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd != nil {
		t.Error("expected nil command when resolveFunc is nil")
	}
}

func TestExpandedRNotResolvableNoOp(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			makeThread("PRRT_ccc", "main.go", 10, false), // ViewerCanResolve = false
		},
		UnresolvedCount: 1,
	})
	app.resolveFunc = func(id string) error { return nil }
	app = sendWindowSize(app, 120, 40)

	// Enter to expand.
	model, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = model.(App)
	if cmd != nil {
		msg := cmd()
		model, _ = app.Update(msg)
		app = model.(App)
	}

	// Press 'r' — should be no-op since ViewerCanResolve is false.
	_, cmd = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd != nil {
		t.Error("expected nil command when ViewerCanResolve is false")
	}
}

func TestStatusOKeyOpensPR(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app = sendWindowSize(app, 80, 24)

	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	if cmd == nil {
		t.Fatal("expected a command from 'o' in status, got nil")
	}
}

func TestStatusOKeyNoRepoNoOp(t *testing.T) {
	app := NewApp("", 0, ViewStatus)
	app = sendWindowSize(app, 80, 24)

	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	if cmd != nil {
		t.Error("expected nil command for 'o' with empty repo")
	}
}

func TestChecksListRKeyRerunsFailed(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewChecksList)
	app.SetChecks(&domain.ChecksResult{
		Checks: []domain.CheckRun{
			{
				ID: 1, Name: "build", Status: "completed", Conclusion: "failure",
				HTMLURL: "https://github.com/owner/repo/actions/runs/12345/job/67890",
			},
		},
		FailCount: 1,
	})
	app = sendWindowSize(app, 80, 24)

	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if cmd == nil {
		t.Fatal("expected a command from 'R' in checks list, got nil")
	}
}

func TestChecksListRKeyNoFailsNoOp(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewChecksList)
	app.SetChecks(&domain.ChecksResult{
		Checks: []domain.CheckRun{
			{ID: 1, Name: "build", Status: "completed", Conclusion: "success"},
		},
		PassCount: 1,
		FailCount: 0,
	})
	app = sendWindowSize(app, 80, 24)

	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if cmd != nil {
		t.Error("expected nil command for 'R' with no failed checks")
	}
}

func TestStatusRKeyRerunsFailed(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.SetChecks(&domain.ChecksResult{
		Checks: []domain.CheckRun{
			{
				ID: 1, Name: "build", Status: "completed", Conclusion: "failure",
				HTMLURL: "https://github.com/owner/repo/actions/runs/99999/job/11111",
			},
		},
		FailCount: 1,
	})
	app = sendWindowSize(app, 80, 24)

	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if cmd == nil {
		t.Fatal("expected a command from 'R' in status, got nil")
	}
}

func TestStatusRKeyNoFailsNoOp(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewStatus)
	app.SetChecks(&domain.ChecksResult{
		PassCount: 3,
		FailCount: 0,
	})
	app = sendWindowSize(app, 80, 24)

	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	if cmd != nil {
		t.Error("expected nil command for 'R' with no failed checks in status")
	}
}

func TestStatusBarShowsFilterIndicator(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewCommentsList)
	app.SetComments(&domain.CommentsResult{
		Threads: []domain.ReviewThread{
			{ID: "t1", Path: "src/main.go", Line: 10, Comments: []domain.Comment{{Author: "a", Body: "b"}}},
			{ID: "t2", Path: "src/util.go", Line: 20, Comments: []domain.Comment{{Author: "a", Body: "b"}}},
		},
		UnresolvedCount: 2,
	})
	app = sendWindowSize(app, 120, 40)

	// No filter initially — status bar should NOT show "filter:".
	output := app.View()
	if strings.Contains(output, "filter:") {
		t.Error("should not show filter indicator initially")
	}

	// Activate filter by pressing 'f' (forwarded to comments list model).
	model, _ := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f")})
	app = model.(App)

	output = app.View()
	if !strings.Contains(output, "filter:") {
		t.Error("missing filter indicator in status bar after pressing 'f'")
	}
}

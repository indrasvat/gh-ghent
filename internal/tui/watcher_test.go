package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/indrasvat/gh-ghent/internal/domain"
	ghub "github.com/indrasvat/gh-ghent/internal/github"
)

func makeChecksResult(checks []domain.CheckRun, overall domain.OverallStatus) *domain.ChecksResult {
	pass, fail := 0, 0
	for _, ch := range checks {
		if ch.Status == "completed" && ch.Conclusion == "success" {
			pass++
		}
		if ch.Status == "completed" && (ch.Conclusion == "failure" || ch.Conclusion == "timed_out") {
			fail++
		}
	}
	return &domain.ChecksResult{
		Checks:        checks,
		OverallStatus: overall,
		PassCount:     pass,
		FailCount:     fail,
		PendingCount:  len(checks) - pass - fail,
	}
}

func TestWatcherEmptyView(t *testing.T) {
	m := watcherModel{}
	view := m.View()
	if view != "" {
		t.Errorf("expected empty view at zero width, got %q", view)
	}
}

func TestWatcherArmsOnCompletedCodeRabbit(t *testing.T) {
	snap := &domain.ActivitySnapshot{
		HeadSHA: "head", Reviewers: []domain.ReviewerState{{Bot: "coderabbit", HeadReviewed: "head", Status: "success"}},
	}
	m := watcherModel{awaitReview: true, baselineHash: ghub.Fingerprint(snap), reviewFetchFn: func() (*domain.ActivitySnapshot, error) {
		return snap, nil
	}}
	m, _ = m.handlePollResult(watchResultMsg{checks: &domain.ChecksResult{HeadSHA: "head", OverallStatus: domain.StatusPass}})
	if !m.reviewArmed || m.state != watchStateAwaitingReview {
		t.Fatal("completed CodeRabbit state should arm quiet detection without fast-settling")
	}
}

func TestWatcherInitialView(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)

	view := m.View()
	if !strings.Contains(view, "watching") {
		t.Error("missing 'watching' in initial view")
	}
	if !strings.Contains(view, "Waiting for first poll") {
		t.Error("missing 'Waiting for first poll' in initial view")
	}
	if !strings.Contains(view, "Event Log") {
		t.Error("missing 'Event Log' header")
	}
	if !strings.Contains(view, "poll: 10s") {
		t.Error("missing poll interval")
	}
}

func TestWatcherPollResult(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "success"},
		{ID: 2, Name: "build", Status: "in_progress"},
	}, domain.StatusPending)

	m, _ = m.handlePollResult(watchResultMsg{checks: checks})

	if m.completed != 1 {
		t.Errorf("completed = %d, want 1", m.completed)
	}
	if m.total != 2 {
		t.Errorf("total = %d, want 2", m.total)
	}
	if len(m.events) != 1 {
		t.Errorf("events = %d, want 1", len(m.events))
	}
	if m.state != watchStatePolling {
		t.Error("expected polling state")
	}

	view := m.View()
	if !strings.Contains(view, "lint") {
		t.Error("missing check name 'lint' in view")
	}
	if !strings.Contains(view, "build") {
		t.Error("missing check name 'build' in view")
	}
}

func TestWatcherAllPass(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "success"},
		{ID: 2, Name: "build", Status: "completed", Conclusion: "success"},
	}, domain.StatusPass)

	m, cmd := m.handlePollResult(watchResultMsg{checks: checks})

	if m.state != watchStateDone {
		t.Errorf("state = %d, want watchStateDone", m.state)
	}
	if cmd != nil {
		t.Error("expected nil cmd on terminal state")
	}

	view := m.View()
	if !strings.Contains(view, "all checks passed") {
		t.Error("missing 'all checks passed' in done view")
	}
}

func TestWatcherFailFast(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "failure"},
		{ID: 2, Name: "build", Status: "in_progress"},
	}, domain.StatusFail)

	m, cmd := m.handlePollResult(watchResultMsg{checks: checks})

	if m.state != watchStateFailed {
		t.Errorf("state = %d, want watchStateFailed", m.state)
	}
	if cmd != nil {
		t.Error("expected nil cmd on terminal state")
	}

	view := m.View()
	if !strings.Contains(view, "failure detected") {
		t.Error("missing 'failure detected' in failed view")
	}
	if !strings.Contains(view, "fail-fast") {
		t.Error("missing 'fail-fast' in event log")
	}
}

func TestWatcherPollError(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)

	m, cmd := m.handlePollResult(watchResultMsg{err: errors.New("network timeout")})

	if m.state != watchStatePolling {
		t.Error("should stay polling after error")
	}
	if cmd == nil {
		t.Error("expected schedule next poll cmd")
	}
	if len(m.events) != 1 {
		t.Errorf("events = %d, want 1", len(m.events))
	}
	if m.events[0].name != "poll error" {
		t.Errorf("event name = %q, want 'poll error'", m.events[0].name)
	}
}

func TestWatcherSeenDedup(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "success"},
	}, domain.StatusPending)

	m, _ = m.handlePollResult(watchResultMsg{checks: checks})
	if len(m.events) != 1 {
		t.Fatalf("events after first poll = %d, want 1", len(m.events))
	}

	// Second poll with same check — should NOT add duplicate event.
	m, _ = m.handlePollResult(watchResultMsg{checks: checks})
	// events = 1 (lint) — NOT duplicated
	lintEvents := 0
	for _, e := range m.events {
		if e.name == "lint" {
			lintEvents++
		}
	}
	if lintEvents != 1 {
		t.Errorf("lint events = %d, want 1 (dedup failed)", lintEvents)
	}
}

func TestWatcherTickIgnoredWhenDone(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.state = watchStateDone

	m, cmd := m.Update(watchTickMsg(time.Now()))
	if cmd != nil {
		t.Error("tick should be ignored when done")
	}
}

func TestWatcherPollCmdNilWithoutFetchFn(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.fetchFn = nil
	cmd := m.pollCmd()
	if cmd != nil {
		t.Error("pollCmd should return nil without fetchFn")
	}
}

func TestWatcherEventLogScroll(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 15) // Small height to trigger scrolling.

	// Add many events.
	for range 20 {
		m.events = append(m.events, watchEvent{
			timestamp: time.Now(),
			icon:      "✓",
			name:      "check",
		})
	}
	m.logOffset = max(len(m.events)-m.eventLogHeight(), 0)

	view := m.View()
	// Should render without panic.
	if view == "" {
		t.Error("expected non-empty view with events")
	}
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{5 * time.Second, "5s"},
		{59 * time.Second, "59s"},
		{60 * time.Second, "1m"},
		{90 * time.Second, "1m 30s"},
		{125 * time.Second, "2m 5s"},
	}
	for _, tt := range tests {
		got := formatDuration(tt.d)
		if got != tt.want {
			t.Errorf("formatDuration(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestWatcherMakeEvent(t *testing.T) {
	m := newWatcherModel(10 * time.Second)

	// Success event.
	ev := m.makeEvent(domain.CheckRun{
		Name:        "lint",
		Status:      "completed",
		Conclusion:  "success",
		StartedAt:   time.Now().Add(-10 * time.Second),
		CompletedAt: time.Now(),
	})
	if ev.name != "lint" {
		t.Errorf("name = %q, want 'lint'", ev.name)
	}
	if !strings.Contains(ev.icon, "✓") {
		t.Error("success event should have ✓ icon")
	}
	if ev.detail == "" {
		t.Error("expected duration detail for completed check")
	}

	// Failure event.
	ev = m.makeEvent(domain.CheckRun{
		Name:       "build",
		Status:     "completed",
		Conclusion: "failure",
	})
	if !strings.Contains(ev.icon, "✗") {
		t.Error("failure event should have ✗ icon")
	}

	// Skipped event.
	ev = m.makeEvent(domain.CheckRun{
		Name:       "deploy",
		Status:     "completed",
		Conclusion: "skipped",
	})
	if !strings.Contains(ev.icon, "—") {
		t.Error("skipped event should have — icon")
	}
}

func TestWatcherAppIntegration(t *testing.T) {
	fetchCalled := false
	fetchFn := func() (*domain.ChecksResult, error) {
		fetchCalled = true
		return makeChecksResult([]domain.CheckRun{
			{ID: 1, Name: "test", Status: "completed", Conclusion: "success"},
		}, domain.StatusPass), nil
	}

	app := NewApp("owner/repo", 42, ViewWatch)
	app.SetWatchFetch(fetchFn, 10*time.Second)
	app = sendWindowSize(app, 100, 30)

	// Init should return commands (spinner + poll).
	initCmd := app.Init()
	if initCmd == nil {
		t.Error("Init should return commands for ViewWatch")
	}

	// The fetch function should be configured.
	if app.watcher.fetchFn == nil {
		t.Error("fetchFn not set on watcher")
	}

	// Simulate a poll result.
	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "test", Status: "completed", Conclusion: "success"},
	}, domain.StatusPass)
	var model tea.Model
	model, _ = app.Update(watchResultMsg{checks: checks})
	app = model.(App)

	if app.watcher.state != watchStateDone {
		t.Errorf("watcher state = %d, want done", app.watcher.state)
	}

	view := app.View()
	if !strings.Contains(view, "all checks passed") {
		t.Error("missing 'all checks passed' in app view")
	}

	// Help bar should show watch keys.
	if !strings.Contains(view, "quit") {
		t.Error("missing watch key bindings in help bar")
	}

	_ = fetchCalled // fetchFn is passed but poll is driven by messages
}

// ── Review-await state machine tests ────────────────────────────

func TestWatcherTransitionToAwaitingReview(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.awaitReview = true
	m.reviewTimeout = 5 * time.Minute
	m.reviewFetchFn = func() (*domain.ActivitySnapshot, error) {
		return &domain.ActivitySnapshot{HeadSHA: "abc123"}, nil
	}

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "success"},
	}, domain.StatusPass)
	checks.HeadSHA = "abc123"

	m, cmd := m.handlePollResult(watchResultMsg{checks: checks})

	if m.state != watchStateAwaitingReview {
		t.Errorf("state = %d, want watchStateAwaitingReview", m.state)
	}
	if cmd == nil {
		t.Error("expected review poll cmd")
	}
	if m.initialHeadSHA != "abc123" {
		t.Errorf("initialHeadSHA = %q, want abc123", m.initialHeadSHA)
	}
	// No baseline → activityCount should be 0 (no pre-CI comparison).
	if m.activityCount != 0 {
		t.Errorf("activityCount = %d, want 0 (no baseline set)", m.activityCount)
	}
}

func TestWatcherBaselineDetectsActivityDuringCI(t *testing.T) {
	// Scenario: bot reviewed during CI. Baseline (before CI) had no threads.
	// When CI completes and review phase starts, snapshot has threads → activity detected.
	emptySnap := &domain.ActivitySnapshot{HeadSHA: "abc123"}
	snapWithThreads := &domain.ActivitySnapshot{
		HeadSHA:     "abc123",
		ThreadCount: 2,
		ThreadIDs:   []string{"t1", "t2"},
	}

	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.awaitReview = true
	m.reviewTimeout = 5 * time.Minute
	m.baselineHash = ghub.Fingerprint(emptySnap) // baseline: no threads
	m.reviewFetchFn = func() (*domain.ActivitySnapshot, error) {
		return snapWithThreads, nil // current: has threads (bot reviewed during CI)
	}

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "ci", Status: "completed", Conclusion: "success"},
	}, domain.StatusPass)
	checks.HeadSHA = "abc123"

	m, _ = m.handlePollResult(watchResultMsg{checks: checks})

	if m.state != watchStateAwaitingReview {
		t.Fatalf("state = %d, want watchStateAwaitingReview", m.state)
	}
	// Baseline comparison should have detected activity during CI.
	if m.activityCount != 1 {
		t.Errorf("activityCount = %d, want 1 (baseline diff = activity during CI)", m.activityCount)
	}
}

func TestWatcherBaselineSameNoFalseActivity(t *testing.T) {
	// Scenario: no new activity during CI. Baseline and current snapshot are the same.
	snap := &domain.ActivitySnapshot{HeadSHA: "abc123"}

	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.awaitReview = true
	m.reviewTimeout = 5 * time.Minute
	m.baselineHash = ghub.Fingerprint(snap)
	m.reviewFetchFn = func() (*domain.ActivitySnapshot, error) {
		return snap, nil // same as baseline
	}

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "ci", Status: "completed", Conclusion: "success"},
	}, domain.StatusPass)
	checks.HeadSHA = "abc123"

	m, _ = m.handlePollResult(watchResultMsg{checks: checks})

	if m.activityCount != 0 {
		t.Errorf("activityCount = %d, want 0 (baseline same = no false activity)", m.activityCount)
	}
}

func TestWatcherBaselineActivityArmsDebounce(t *testing.T) {
	// When baseline detected activity (activityCount=1 at start), the watcher
	// should enter tail confirmation after 30s of idle instead of exiting
	// immediately on the first quiet poll.
	snapWithThreads := &domain.ActivitySnapshot{
		HeadSHA:     "abc123",
		ThreadCount: 2,
		ThreadIDs:   []string{"t1", "t2"},
	}

	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now().Add(-1 * time.Minute)
	m.lastActivityAt = time.Now().Add(-35 * time.Second) // 35s idle
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.activityCount = 1
	m.reviewArmed = true // baseline detected activity → quiet detector armed
	m.prevHash = ghub.Fingerprint(snapWithThreads)

	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{snapshot: snapWithThreads})

	if m.state != watchStateAwaitingReview {
		t.Errorf("state = %d, want watchStateAwaitingReview (should enter tail confirmation)", m.state)
	}
	if cmd == nil {
		t.Error("expected follow-up review poll cmd during tail confirmation")
	}
	if m.reviewTailIndex != 0 {
		t.Errorf("reviewTailIndex = %d, want 0", m.reviewTailIndex)
	}
}

func TestWatcherCIFailSkipsReviewAwait(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.awaitReview = true
	m.reviewTimeout = 5 * time.Minute

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "failure"},
	}, domain.StatusFail)

	m, _ = m.handlePollResult(watchResultMsg{checks: checks})

	if m.state != watchStateFailed {
		t.Errorf("state = %d, want watchStateFailed (CI fail should skip review)", m.state)
	}
}

func TestWatcherReviewSettled(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now().Add(-2 * time.Minute)
	m.lastActivityAt = time.Now().Add(-35 * time.Second) // 35s idle > 30s debounce
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.activityCount = 1
	m.reviewArmed = true // must have seen review state for debounce to fire

	// Set prevHash to match what an empty snapshot would produce,
	// so the fingerprint doesn't change (which would reset lastActivityAt).
	snap := &domain.ActivitySnapshot{HeadSHA: "abc123"}
	m.prevHash = ghub.Fingerprint(snap) // same hash → no activity reset

	var cmd tea.Cmd
	m, cmd = m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})
	if m.state != watchStateAwaitingReview {
		t.Fatalf("state after entering tail = %d, want watchStateAwaitingReview", m.state)
	}
	if cmd == nil {
		t.Fatal("expected tail confirmation cmd")
	}

	m, cmd = m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})
	if m.state != watchStateAwaitingReview {
		t.Fatalf("state after first tail probe = %d, want watchStateAwaitingReview", m.state)
	}
	if cmd == nil {
		t.Fatal("expected second tail confirmation cmd")
	}

	m, _ = m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	if m.state != watchStateDone {
		t.Errorf("state = %d, want watchStateDone (review settled)", m.state)
	}

	// Check that a settlement event was logged.
	found := false
	for _, e := range m.events {
		if strings.Contains(e.name, "Reviews settled") {
			found = true
		}
	}
	if !found {
		t.Error("missing 'Reviews settled' event")
	}
	if m.reviewTailProbes != 2 {
		t.Errorf("reviewTailProbes = %d, want 2", m.reviewTailProbes)
	}
}

func TestWatcherReviewFirstSuccessfulPollSeedsBaseline(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now().Add(-20 * time.Second)
	m.reviewDeadline = time.Now().Add(2 * time.Minute)
	m.lastActivityAt = time.Now().Add(-20 * time.Second)
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.baselineHash = ghub.Fingerprint(&domain.ActivitySnapshot{HeadSHA: "abc123"})

	snap := &domain.ActivitySnapshot{
		HeadSHA:     "abc123",
		ThreadCount: 1,
		ThreadIDs:   []string{"t1"},
	}
	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	if m.activityCount != 0 {
		t.Fatalf("activityCount = %d, want 0 on first successful poll", m.activityCount)
	}
	if !m.reviewArmed {
		t.Fatal("expected reviewArmed to be true when existing review state is discovered")
	}
	if m.prevHash != ghub.Fingerprint(snap) {
		t.Fatal("expected prevHash to be seeded from first successful poll")
	}
	if cmd == nil {
		t.Fatal("expected next review poll to be scheduled")
	}

	found := false
	for _, e := range m.events {
		if strings.Contains(e.name, "Existing review state detected") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing existing review state event")
	}
}

func TestWatcherReviewNoActivityWaitsForTimeout(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now()
	m.lastActivityAt = time.Now().Add(-35 * time.Second) // 35s idle but...
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.activityCount = 0 // zero activity — debounce must NOT fire

	snap := &domain.ActivitySnapshot{HeadSHA: "abc123"}
	m.prevHash = ghub.Fingerprint(snap)

	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	// Should NOT settle — must keep waiting because no activity seen yet.
	if m.state != watchStateAwaitingReview {
		t.Errorf("state = %d, want watchStateAwaitingReview (zero activity = keep waiting)", m.state)
	}
	if cmd == nil {
		t.Error("expected schedule next review poll cmd")
	}
}

func TestWatcherReviewHeadSHAChange(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now()
	m.lastActivityAt = time.Now()
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.prevHash = "somehash"
	m.seen = make(map[int64]string)
	m.fetchFn = func() (*domain.ChecksResult, error) {
		return makeChecksResult(nil, domain.StatusPending), nil
	}

	// New push: head SHA changed.
	snap := &domain.ActivitySnapshot{HeadSHA: "def456"}
	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	if m.state != watchStatePolling {
		t.Errorf("state = %d, want watchStatePolling (should restart CI watch)", m.state)
	}
	if cmd == nil {
		t.Error("expected poll cmd to restart CI watch")
	}
}

func TestWatcherReviewTimeout(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now().Add(-6 * time.Minute) // 6 min > 5 min timeout
	m.lastActivityAt = time.Now()                      // still active (not debounced)
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.prevHash = "somehash"

	snap := &domain.ActivitySnapshot{HeadSHA: "abc123"}
	m, _ = m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	if m.state != watchStateDone {
		t.Errorf("state = %d, want watchStateDone (timeout should finish)", m.state)
	}

	found := false
	for _, e := range m.events {
		if strings.Contains(e.name, "Review timeout") {
			found = true
		}
	}
	if !found {
		t.Error("missing 'Review timeout' event")
	}
}

func TestWatcherReviewDeadlineBeatsTailSettle(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now().Add(-2 * time.Minute)
	m.reviewTimeout = 5 * time.Minute
	m.reviewDeadline = time.Now().Add(-1 * time.Second)
	m.lastActivityAt = time.Now().Add(-35 * time.Second)
	m.initialHeadSHA = "abc123"
	m.reviewArmed = true
	m.reviewTailIndex = len(m.reviewTailIntervals) - 1
	m.reviewTailProbes = 1
	snap := &domain.ActivitySnapshot{HeadSHA: "abc123"}
	m.prevHash = ghub.Fingerprint(snap)

	m, _ = m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	if m.state != watchStateDone {
		t.Fatalf("state = %d, want watchStateDone", m.state)
	}
	found := false
	for _, e := range m.events {
		if strings.Contains(e.name, "Review timeout") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing review timeout event")
	}
}

func TestWatcherReviewNewActivityRearmsTail(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now().Add(-2 * time.Minute)
	m.reviewTimeout = 5 * time.Minute
	m.reviewDeadline = time.Now().Add(2 * time.Minute)
	m.lastActivityAt = time.Now().Add(-35 * time.Second)
	m.initialHeadSHA = "abc123"
	m.activityCount = 1
	m.reviewArmed = true
	baseSnap := &domain.ActivitySnapshot{HeadSHA: "abc123"}
	m.prevHash = ghub.Fingerprint(baseSnap)

	m, _ = m.handleReviewPollResult(reviewPollResultMsg{snapshot: baseSnap})
	if m.reviewTailIndex != 0 {
		t.Fatalf("reviewTailIndex = %d, want 0 after entering tail", m.reviewTailIndex)
	}

	newSnap := &domain.ActivitySnapshot{HeadSHA: "abc123", ThreadCount: 1, ThreadIDs: []string{"t1"}}
	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{snapshot: newSnap})

	if m.reviewTailIndex != -1 {
		t.Errorf("reviewTailIndex = %d, want -1 after rearm", m.reviewTailIndex)
	}
	if !m.reviewTailRearmed {
		t.Error("expected reviewTailRearmed to be true")
	}
	if cmd == nil {
		t.Error("expected follow-up poll cmd after rearm")
	}
}

func TestWatcherReviewNewActivity(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now()
	m.lastActivityAt = time.Now()
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"
	m.prevHash = "oldhash"

	// New activity: different snapshot produces different hash.
	snap := &domain.ActivitySnapshot{
		HeadSHA:     "abc123",
		ThreadCount: 1,
		ThreadIDs:   []string{"t1"},
	}
	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{snapshot: snap})

	if m.state != watchStateAwaitingReview {
		t.Errorf("state = %d, want watchStateAwaitingReview (still active)", m.state)
	}
	if m.activityCount != 1 {
		t.Errorf("activityCount = %d, want 1", m.activityCount)
	}
	if cmd == nil {
		t.Error("expected schedule next review poll cmd")
	}
}

func TestWatcherReviewPollError(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now()
	m.lastActivityAt = time.Now()
	m.reviewTimeout = 5 * time.Minute
	m.initialHeadSHA = "abc123"

	m, cmd := m.handleReviewPollResult(reviewPollResultMsg{err: errors.New("network error")})

	if m.state != watchStateAwaitingReview {
		t.Error("should stay in awaiting review after poll error")
	}
	if cmd == nil {
		t.Error("expected schedule next review poll cmd")
	}
}

func TestWatcherAwaitingReviewView(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.state = watchStateAwaitingReview
	m.reviewStartAt = time.Now()
	m.lastActivityAt = time.Now()
	m.reviewTimeout = 5 * time.Minute

	view := m.View()
	if !strings.Contains(view, "awaiting reviews") {
		t.Error("missing 'awaiting reviews' in view")
	}
	if !strings.Contains(view, "idle:") {
		t.Error("missing 'idle:' in review-await view")
	}
	if !strings.Contains(view, "timeout:") {
		t.Error("missing 'timeout:' in review-await view")
	}
}

func TestWatcherReviewTickIgnoredWhenNotAwaiting(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.state = watchStateDone

	m, cmd := m.Update(reviewTickMsg(time.Now()))
	if cmd != nil {
		t.Error("review tick should be ignored when not awaiting")
	}
}

func TestWatcherStatusTransitionOnPass(t *testing.T) {
	m := newWatcherModel(10 * time.Second)
	m.setSize(100, 30)
	m.statusTransition = true
	// No awaitReview — should go straight to done with watchDoneMsg.

	checks := makeChecksResult([]domain.CheckRun{
		{ID: 1, Name: "lint", Status: "completed", Conclusion: "success"},
	}, domain.StatusPass)

	m, cmd := m.handlePollResult(watchResultMsg{checks: checks})

	if m.state != watchStateDone {
		t.Errorf("state = %d, want watchStateDone", m.state)
	}
	if cmd == nil {
		t.Error("expected watchDoneMsg cmd for status transition")
	}
}

func TestWatcherStatusBar(t *testing.T) {
	app := NewApp("owner/repo", 42, ViewWatch)
	app.SetWatchFetch(func() (*domain.ChecksResult, error) {
		return nil, nil
	}, 10*time.Second)

	checks := &domain.ChecksResult{
		PassCount: 2,
		FailCount: 1,
		HeadSHA:   "abc1234567890",
	}
	app.SetChecks(checks)
	app = sendWindowSize(app, 100, 30)

	view := app.View()
	// Status bar should show HEAD SHA and pass/fail counts.
	if !strings.Contains(view, "abc1234") {
		t.Error("missing HEAD SHA in status bar")
	}
	if !strings.Contains(view, "2 passed") {
		t.Error("missing pass count in status bar")
	}
	if !strings.Contains(view, "1 failed") {
		t.Error("missing fail count in status bar")
	}
}

package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestReplyResponseParsing(t *testing.T) {
	data, err := os.ReadFile("../../testdata/rest/reply_comment.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var resp replyResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}

	want := replyResponse{
		ID:        2001,
		NodeID:    "PRRC_reply1",
		Body:      "Acknowledged — will fix in next push",
		HTMLURL:   "https://github.com/owner/repo/pull/42#discussion_r2001",
		CreatedAt: mustParseTime(t, "2026-02-22T14:00:00Z"),
	}

	if diff := cmp.Diff(want, resp); diff != "" {
		t.Errorf("replyResponse mismatch (-want +got):\n%s", diff)
	}
}

const postedReply = `{"id":5029364595,"html_url":"https://github.com/o/r/pull/42#discussion_r5029364595","body":"done","created_at":"2026-12-23T07:47:53Z"}`

// threadLookup is GitHub's answer to replyTargetQuery for a thread on PR #42
// whose first returned comment is firstComment.
func threadLookup(firstComment string) fakeResponse {
	return fakeResponse{200, fmt.Sprintf(`{"data":{"repository":{"pullRequest":{"id":"PR_42"}},
		"node":{"viewerCanReply":true,"pullRequest":{"id":"PR_42"},"comments":{"nodes":[%s]}}}}`, firstComment)}
}

func repliesPath(commentID int64) string {
	return fmt.Sprintf("repos/o/r/pulls/42/comments/%d/replies", commentID)
}

func TestReplyToThread_PostsToRoot(t *testing.T) {
	const root = int64(5029361649) // beyond 32 bits, as GitHub's ids now are
	tests := []struct {
		name         string
		firstComment string
	}{
		{"root returned first", `{"fullDatabaseId":"5029361649","replyTo":null}`},
		{"a reply returned first", `{"fullDatabaseId":"5029362011","replyTo":{"fullDatabaseId":"5029361649","replyTo":null}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, f := newFakeClient(t, map[string]fakeResponse{
				"graphql":         threadLookup(tt.firstComment),
				repliesPath(root): {201, postedReply},
			})
			got, err := c.ReplyToThread(t.Context(), "o", "r", 42, "PRRT_1", "done")
			if err != nil {
				t.Fatalf("ReplyToThread: %v", err)
			}
			if diff := cmp.Diff([]string{"graphql", repliesPath(root)}, f.calls); diff != "" {
				t.Errorf("requests (-want +got):\n%s", diff)
			}
			if got.CommentID != 5029364595 || got.ThreadID != "PRRT_1" || !strings.HasSuffix(got.URL, "r5029364595") {
				t.Errorf("result = %+v", got)
			}
		})
	}
}

// Nothing may be posted unless the thread is on this PR, open to the viewer,
// and has a root comment.
func TestReplyToThread_RefusesWithoutPosting(t *testing.T) {
	const pr = `"repository":{"pullRequest":{"id":"PR_42"}}`
	tests := []struct {
		name   string
		lookup string
		want   string
	}{
		{"no such thread", `{"data":{` + pr + `,"node":null},"errors":[{"type":"NOT_FOUND","path":["node"],"message":"Could not resolve to a node"}]}`, "thread PRRT_1 not found on PR #42"},
		{"thread on another PR", `{"data":{` + pr + `,"node":{"viewerCanReply":true,"pullRequest":{"id":"PR_7"},"comments":{"nodes":[{"fullDatabaseId":"1","replyTo":null}]}}}}`, "thread PRRT_1 not found on PR #42"},
		{"no such PR", `{"data":{"repository":{"pullRequest":null},"node":null},"errors":[{"type":"NOT_FOUND","path":["repository","pullRequest"],"message":"Could not resolve to a PullRequest with the number of 42."}]}`, "PR #42 in o/r not found"},
		{"viewer cannot reply", `{"data":{` + pr + `,"node":{"viewerCanReply":false,"pullRequest":{"id":"PR_42"},"comments":{"nodes":[{"fullDatabaseId":"1","replyTo":null}]}}}}`, "cannot reply"},
		{"no comments", threadLookup("").body, "no root comment"},
		{"no root", threadLookup(`{"fullDatabaseId":"3","replyTo":{"fullDatabaseId":"2","replyTo":{"id":"PRRC_1"}}}`).body, "no root comment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, f := newFakeClient(t, map[string]fakeResponse{"graphql": {200, tt.lookup}})
			_, err := c.ReplyToThread(t.Context(), "o", "r", 42, "PRRT_1", "done")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
			if diff := cmp.Diff([]string{"graphql"}, f.calls); diff != "" {
				t.Errorf("requests (-want +got):\n%s", diff)
			}
		})
	}
}

// GitHub may have saved the reply before a 5xx or a broken response, so the
// POST is sent once and the caller is told how to check.
func TestReplyToThread_UnclearFailureIsNotRetried(t *testing.T) {
	for _, resp := range []fakeResponse{{502, `{"message":"Server Error"}`}, {201, `{"id":`}} {
		t.Run(fmt.Sprint(resp.status), func(t *testing.T) {
			c, f := newFakeClient(t, map[string]fakeResponse{
				"graphql":      threadLookup(`{"fullDatabaseId":"9","replyTo":null}`),
				repliesPath(9): resp,
			})
			_, err := c.ReplyToThread(t.Context(), "o", "r", 42, "PRRT_1", "done")
			if err == nil {
				t.Fatal("want an error")
			}
			for _, want := range []string{"may have been posted", "gh api repos/o/r/pulls/42/comments", "in_reply_to_id == 9"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to contain %q", err, want)
				}
			}
			if posts := len(f.calls) - 1; posts != 1 {
				t.Errorf("reply posted %d times, want 1: %v", posts, f.calls)
			}
		})
	}
}

func TestReplyToThread_RefusedByGitHub(t *testing.T) {
	post := func(t *testing.T, refusal fakeResponse) error {
		c, _ := newFakeClient(t, map[string]fakeResponse{
			"graphql":      threadLookup(`{"fullDatabaseId":"9","replyTo":null}`),
			repliesPath(9): refusal,
		})
		_, err := c.ReplyToThread(t.Context(), "o", "r", 42, "PRRT_1", "done")
		if err == nil {
			t.Fatal("want an error")
		}
		return err
	}

	t.Run("viewer has a pending review", func(t *testing.T) {
		err := post(t, fakeResponse{422, `{"message":"Validation Failed","errors":[{"resource":"PullRequestReview",
			"code":"custom","field":"user_id","message":"user_id can only have one pending review per pull request"}]}`})
		if !strings.Contains(err.Error(), "not posted") || !strings.Contains(err.Error(), "submitted or discarded") {
			t.Errorf("err = %v, want it to name the pending review as the cause", err)
		}
	})

	t.Run("rate limited", func(t *testing.T) {
		err := post(t, fakeResponse{403, `{"message":"You have exceeded a secondary rate limit"}`})
		var limited *RateLimitError
		if !errors.As(err, &limited) || strings.Contains(err.Error(), "may have been posted") {
			t.Errorf("err = %v, want a plain RateLimitError", err)
		}
	})
}

func TestParseReset_PrefersRetryAfter(t *testing.T) {
	h := http.Header{}
	h.Set("X-RateLimit-Reset", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
	h.Set("Retry-After", "60")
	if wait := time.Until(parseResetFromHeaders(h)); wait > time.Minute || wait < 50*time.Second {
		t.Errorf("wait = %s, want about 60s: Retry-After is the secondary limit's own wait", wait)
	}
}

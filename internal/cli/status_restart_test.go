package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"

	ghub "github.com/indrasvat/gh-ghent/internal/github"
)

type statusRestartTransport struct {
	pulls   int
	graphQL string
}

func (t *statusRestartTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body := t.graphQL
	switch {
	case strings.HasSuffix(r.URL.Path, "/pulls/1"):
		t.pulls++
		head := "old"
		if t.pulls > 2 {
			head = "794836ff1b8f44d0108a3e3af4f404e24ee37482"
		}
		body = `{"head":{"sha":"` + head + `"}}`
	case strings.HasSuffix(r.URL.Path, "/check-runs"):
		body = `{"total_count":1,"check_runs":[{"id":1,"name":"ci","status":"completed","conclusion":"success"}]}`
	case strings.HasSuffix(r.URL.Path, "/status"):
		body = `{"total_count":0,"statuses":[]}`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestStatusRestartKeepsProgressJSON(t *testing.T) {
	fixture, err := os.ReadFile("../../testdata/graphql/pr_codex_state.json")
	if err != nil {
		t.Fatal(err)
	}
	transport := &statusRestartTransport{graphQL: strings.ReplaceAll(string(fixture),
		"abbdc99f24a5c0ce0e052ebb11499fe9aec0d34d", "794836ff1b8f44d0108a3e3af4f404e24ee37482")}
	opts := api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: transport, LogIgnoreEnv: true}
	rest, err := api.NewRESTClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	gql, err := api.NewGraphQLClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	client, err := ghub.New(ghub.WithRESTClient(rest), ghub.WithGraphQLClient(gql))
	if err != nil {
		t.Fatal(err)
	}
	oldFlags, oldClient := Flags, ghClient
	t.Cleanup(func() { Flags, ghClient = oldFlags, oldClient })
	Flags, ghClient = GlobalFlags{Repo: "o/r", PR: 1, Format: "json", Solo: true}, client
	var progress, stdout bytes.Buffer
	cmd := newStatusCmd()
	cmd.SetArgs([]string{"--await-review"})
	cmd.SetErr(&progress)
	cmd.SetOut(&stdout)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	restarted := false
	for _, line := range strings.Split(strings.TrimSpace(progress.String()), "\n") {
		var event struct {
			Type           string `json:"type"`
			RestartHeadSHA string `json:"restart_head_sha"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil || event.Type != "progress" {
			t.Fatalf("stderr line isn't typed JSON progress: %q (%v)", line, err)
		}
		restarted = restarted || event.RestartHeadSHA != ""
	}
	if !restarted || !json.Valid(stdout.Bytes()) {
		t.Fatal("want a typed restart event and one final JSON result")
	}
}

package formatter

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

func TestJSONProgressHasType(t *testing.T) {
	var out bytes.Buffer
	if err := (&JSONFormatter{}).FormatWatchStatus(&out, &domain.WatchStatus{}); err != nil {
		t.Fatal(err)
	}
	var progress struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(out.Bytes(), &progress); err != nil {
		t.Fatal(err)
	}
	if progress.Type != "progress" {
		t.Fatalf("watch event type = %q, want progress", progress.Type)
	}
}

func TestAwaitStatusFormatsOneJSONLine(t *testing.T) {
	for _, compact := range []bool{false, true} {
		f := &JSONFormatter{SingleLineStatus: true}
		var out bytes.Buffer
		format := f.FormatStatus
		if compact {
			format = f.FormatCompactStatus
		}
		result := &domain.StatusResult{MergeState: "BLOCKED", Blockers: []string{"github_blocked"}}
		if err := format(&out, result); err != nil {
			t.Fatal(err)
		}
		if lines := bytes.Count(out.Bytes(), []byte("\n")); lines != 1 {
			t.Fatalf("stdout lines = %d, want one", lines)
		}
		decoder := json.NewDecoder(&out)
		var decoded domain.StatusResult
		if err := decoder.Decode(&decoded); err != nil || decoded.MergeState != result.MergeState ||
			len(decoded.Blockers) != 1 || decoded.Blockers[0] != "github_blocked" {
			t.Fatalf("got merge state %q, blockers %v, decode error %v", decoded.MergeState, decoded.Blockers, err)
		}
		if err := decoder.Decode(&decoded); !errors.Is(err, io.EOF) {
			t.Fatalf("second decode = %v, want EOF", err)
		}
	}
}

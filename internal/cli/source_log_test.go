package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/write"
)

// The stages do not log the source themselves: each command binds it to the
// logger, so every line has the key source once.
func TestStageLinesHaveSourceOnce(t *testing.T) {
	writeArgs := func(planFile, dir, modelURL string, extra ...string) []string {
		return append([]string{"write", "--plan", planFile, "--knowledge-dir", dir, "--model-base-url", modelURL, "--model", "m1"}, extra...)
	}
	cases := map[string]struct {
		args func(t *testing.T) []string
		want []string // messages the log must have
	}{
		"plan": {func(t *testing.T) []string {
			_, dir := planFixture(t, "ahead")
			return planArgs(dir)
		}, []string{"unrouted path"}},
		"reconcile": {func(t *testing.T) []string {
			_, dir, _ := reconcileFixture(t)
			if err := os.WriteFile(filepath.Join(dir, "product", "broken.md"), []byte("---\ntype: [\n---\n# Broken\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return reconcileArgs(dir)
		}, []string{
			"cursor diverged: propose re-anchors it at the reconciled commit",
			"deletion candidate: no routed source path is left",
			"page planned",
			"page skipped: malformed frontmatter",
		}},
		"write": {func(t *testing.T) []string {
			fake, dir, planFile := writeFixture(t)
			fake.SetCompare("acme/api", planCursor, planHead, []byte(`{"status":"ahead","total_commits":1,"commits":[{"sha":"`+planHead+`"}],"files":[
				{"filename":"api/handler.go","status":"modified","patch":"@@ -1 +1 @@\n-old\n+new\n","changes":2}]}`))
			fake.SetCommitPulls("acme/api", planHead, []byte(`[{"number":12,"title":"`+strings.Repeat("a", write.MaxPRContextBytes+1)+`","merged_at":"2026-11-18T10:00:00Z"}]`))
			model := newModelStub(t, func(*http.Request) (int, string) {
				return http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"not a page"},"finish_reason":"stop"}]}`
			})
			return writeArgs(planFile, dir, model.URL)
		}, []string{"PR context over its budget: oldest pull requests left out of the prompts", "page rejected", "page processed"}},
		"write over the token budget": {func(t *testing.T) []string {
			_, dir, planFile := writeFixture(t)
			return writeArgs(planFile, dir, newModelStub(t, noChange).URL, "--max-tokens-per-page", "1")
		}, []string{"page over the token budget: dropped"}},
		"propose": {func(t *testing.T) []string {
			_, dir, planFile, reportFile, base := proposeFixture(t, "acme/kb")
			return proposeArgs("acme/kb", dir, planFile, reportFile, base)
		}, []string{"knowledge PR opened"}},
		"review": {func(t *testing.T) []string {
			fake, planFile := reviewFixture(t)
			files := strings.Repeat(`{"filename":"f","status":"modified"},`, plan.MaxCompareFiles)
			fake.SetCompare("acme/api", "a", gateSource, []byte(`{"status":"ahead","files":[`+strings.TrimSuffix(files, ",")+`]}`))
			model := newModelStub(t, func(*http.Request) (int, string) { return http.StatusOK, reviewSupported })
			return reviewArgs(planFile, model.URL)
		}, []string{"source range too large to list: every page fails with patch_unavailable", "page reviewed"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			args := tc.args(t)
			t.Setenv("GITHUB_TOKEN", "ghp_test0123456789")
			code, _, errOut := runCLI(t, BuildInfo{}, append([]string{"--log-format", "json", "--log-level", "debug"}, args...)...)
			if code != 0 {
				t.Fatalf("exit %d, stderr:\n%s", code, errOut)
			}
			logged := map[string]bool{}
			for line := range strings.Lines(errOut) {
				var rec struct{ Msg, Source string }
				if err := json.Unmarshal([]byte(line), &rec); err != nil {
					t.Fatalf("line is not JSON: %v\n%s", err, line)
				}
				logged[rec.Msg] = true
				// A quote inside a value is escaped, so this matches keys only.
				if n := strings.Count(line, `"source":`); n != 1 || rec.Source != "acme/api" {
					t.Errorf("line has the key source %d times, want once with acme/api: %s", n, line)
				}
			}
			for _, msg := range tc.want {
				if !logged[msg] {
					t.Errorf("no line %q in the log:\n%s", msg, errOut)
				}
			}
		})
	}
}

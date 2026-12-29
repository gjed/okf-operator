package controller

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
)

// repeatedKeys returns the path of every key that an object in the JSON text
// holds more than once. Decoding into a map would hide them.
func repeatedKeys(text string) ([]string, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	var out []string
	var value func(path string) error
	value = func(path string) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		open, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		seen := map[string]bool{}
		for dec.More() {
			at := path + "[]"
			if open == '{' {
				key, err := dec.Token()
				if err != nil {
					return err
				}
				name := key.(string)
				at = strings.TrimPrefix(path+"."+name, ".")
				if seen[name] {
					out = append(out, at)
				}
				seen[name] = true
			}
			if err := value(at); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	}
	for dec.More() {
		if err := value(""); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func TestRepeatedKeys(t *testing.T) {
	for text, want := range map[string][]string{
		`{"a":1,"b":{"a":2},"c":[{"a":3},{"a":4}]}`: nil,
		`{"a":1,"b":2,"a":1}`:                       {"a"},
		`{"b":{"c":1,"c":2}}`:                       {"b.c"},
		`{"b":[{"c":{},"c":[]}]}`:                   {"b[].c"},
		"{\"a\":1}\n{\"a\":1,\"a\":2}\n":            {"a"},
	} {
		if got, err := repeatedKeys(text); err != nil || !slices.Equal(got, want) {
			t.Errorf("repeatedKeys(%s) = %v, %v, want %v", text, got, err, want)
		}
	}
	if _, err := repeatedKeys(`{"a":`); err == nil {
		t.Error("no error for a truncated line")
	}
}

// planToReview is a source with new commits behind a cursor that can be
// planned, whose first PR passes the gate and the review.
func planToReview(t *testing.T) *SourceReconciler {
	var calls atomic.Int32
	m := newModel(t, func(r *http.Request) (int, string) {
		if calls.Add(1) == 1 {
			return pageReply(r)
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"role": "assistant", "content": rrVerdict}, "finish_reason": "stop",
		}}})
		return http.StatusOK, string(b)
	})
	fake, head, _, r, _, _ := newRunFixture(t, m, 0)
	fake.SetCommit("acme/api", head)
	fake.SetCompare("acme/api", runBase, head, []byte(`{"status":"ahead","files":[
		{"filename":"README.md","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-old\n+new\n"},
		{"filename":"src/a.go","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-package old\n+package a\n"}]}`))
	fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", runBase+"\n")
	fake.SetFile("acme/kb", "main", ".kb/policy.yaml", rrPolicy)
	// The gate reads the PR the run has just opened.
	fake.SetHook(func(req *http.Request) {
		prs := fake.PullRequests("acme/kb")
		if len(prs) == 0 || !strings.Contains(req.URL.Path, "/pulls/"+strconv.Itoa(prs[0].Number)) {
			return
		}
		fake.SetRepo("acme/kb", "main", fake.Ref("acme/kb", "main"))
		fake.SetPull("acme/kb", prs[0].Number, githubtest.Pull{Head: fake.Ref("acme/kb", "okf/acme/api"), BaseRef: "main", MergeStates: []string{"clean"}})
		fake.SetPullFiles("acme/kb", prs[0].Number, []githubtest.PullFile{{Filename: runPagePath, Status: "modified", Additions: 3, Deletions: 2}})
	})
	return r
}

// The run's logger carries source, knowledge_repo and mode, so a stage that
// logs one of them again writes a JSON object with a repeated key.
func TestRunLogsHaveNoRepeatedKeys(t *testing.T) {
	cases := map[string]struct {
		setup func(t *testing.T) *SourceReconciler
		mode  string
		want  []string // messages the log must have
	}{
		"plan run that reaches the review": {planToReview, v1alpha1.ModePlan,
			[]string{"unrouted path", "page processed", "knowledge PR opened", "page reviewed", "approval decided", "run succeeded"}},
		"reconcile run": {func(t *testing.T) *SourceReconciler {
			fake, _, _, r, _, _ := newRunFixture(t, newModel(t, pageReply), 8*24*time.Hour)
			fake.SetFile("acme/kb", "main", "product/gone.md", strings.Replace(runOldPage, "src/a.go", "gone/g.go", 1))
			return r
		}, v1alpha1.ModeReconcile, []string{
			"cursor diverged: propose re-anchors it at the reconciled commit",
			"deletion candidate: no routed source path is left",
			"page planned",
			"page processed",
			"deletion candidate: no routed source path is left, a human must remove or reroute the page",
			"knowledge PR opened",
		}},
		"bot PR repair over its range": {func(t *testing.T) *SourceReconciler {
			f := newRereview(t, "dirty", "clean", 1)
			f.fake.SetFile("acme/kb", "main", runPagePath, humanPage)
			return f.r
		}, v1alpha1.ModePlan, []string{"page processed", "bot PR repaired: default branch merged in", "page reviewed"}},
		"bot PR repair from provenance": {func(t *testing.T) *SourceReconciler {
			fake, _, r, head, n := botPRFixture(t, "", "dirty")
			fake.SetPullBody("acme/kb", n, "<!-- okf:range "+runBase+".."+head+" -->\n### reconcile acme/api\n")
			fake.SetFile("acme/kb", "main", runPagePath, humanPage)
			return r
		}, v1alpha1.ModePlan, []string{
			"bot PR range cannot be used: regenerating from provenance",
			"page planned",
			"bot PR repaired: default branch merged in",
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := tc.setup(t)
			logs := &syncBuffer{}
			r.Logger = testLogger(logs)
			r.Pipeline.(*Runner).Logger = r.Logger
			if st := runSource(t, r); st.LastError != "" || st.LastRunMode != tc.mode {
				t.Fatalf("status = %+v\nlogs:\n%s", st, logs.String())
			}
			logged := map[string]bool{}
			for line := range strings.Lines(logs.String()) {
				repeated, err := repeatedKeys(line)
				if err != nil {
					t.Fatalf("%v: %s", err, line)
				}
				if len(repeated) > 0 {
					t.Errorf("keys %v are repeated in %s", repeated, line)
				}
				var rec struct{ Msg string }
				if err := json.Unmarshal([]byte(line), &rec); err != nil {
					t.Fatal(err)
				}
				logged[rec.Msg] = true
			}
			for _, msg := range tc.want {
				if !logged[msg] {
					t.Errorf("no line %q in the log:\n%s", msg, logs.String())
				}
			}
		})
	}
}

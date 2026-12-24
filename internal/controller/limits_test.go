package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
)

const (
	bigPage    = "product/big.md"
	bigRouting = runRouting + "      - page: product/big.md\n        paths: [\"big/**\"]\n"
)

// overBudgetFixture is newRunFixture with a second page, too large for the
// default token budget, and both routes changed since runBase, where the
// cursor is. It returns the source head.
func overBudgetFixture(t *testing.T, created time.Duration) (*githubtest.Fake, *modelStub, *SourceReconciler, *syncBuffer, string) {
	t.Helper()
	m := newModel(t, pageReply)
	fake, _, _, r, _, runLogs := newRunFixture(t, m, created)
	fake.SetFile("acme/api", "main", "big/b.go", "package b\n")
	head := fake.Ref("acme/api", "main")
	fake.SetRepo("acme/api", "main", head)
	fake.SetCompare("acme/api", runBase, head, []byte(`{"status":"ahead","files":[
		{"filename":"src/a.go","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-package old\n+package a\n"},
		{"filename":"big/b.go","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-package old\n+package b\n"}]}`))
	fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", runBase+"\n")
	fake.SetFile("acme/kb", "main", ".kb/routing.yaml", bigRouting)
	// Two small pages sorting before big.md are the style references, so the
	// large page never counts against another page's budget.
	for _, p := range []string{"product/aa.md", "product/ab.md"} {
		fake.SetFile("acme/kb", "main", p, "---\ntype: concept\n---\n# Reference\n")
	}
	fake.SetFile("acme/kb", "main", bigPage, strings.Replace(runOldPage, "src/a.go", "big/b.go", 1)+strings.Repeat("A long line of the page.\n", 2500))
	return fake, m, r, runLogs, head
}

func setLimits(t *testing.T, r *SourceReconciler, l v1alpha1.Limits) {
	t.Helper()
	kb := &v1alpha1.KnowledgeBase{}
	if err := r.Client.Get(context.Background(), keyOf("kb"), kb); err != nil {
		t.Fatal(err)
	}
	kb.Spec.Limits = &l
	if err := r.Client.Update(context.Background(), kb); err != nil {
		t.Fatal(err)
	}
}

func runSource(t *testing.T, r *SourceReconciler) v1alpha1.SourceStatus {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), request("api")); err != nil {
		t.Fatal(err)
	}
	return getSource(t, r, "api").Status
}

func maxTokensSent(t *testing.T, body string) int {
	t.Helper()
	var req struct {
		MaxTokens int `json:"max_tokens"`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	return req.MaxTokens
}

func TestRunnerMaxPagesLimit(t *testing.T) {
	_, m, r, _, _ := overBudgetFixture(t, 0)
	setLimits(t, r, v1alpha1.Limits{MaxPages: 1})

	st := runSource(t, r)
	if !strings.Contains(st.LastError, "over --max-pages 1") || m.calls != 0 {
		t.Fatalf("status = %+v, model calls %d", st, m.calls)
	}
}

func TestRunnerReviewGetsTheKnowledgeBaseLimit(t *testing.T) {
	f := newRereview(t, "behind", "clean", 0)
	f.fake.SetFile("acme/kb", "main", "product/news.md", "---\ntype: concept\n---\n# News\n")
	f.remember(f.old)
	setLimits(t, f.r, v1alpha1.Limits{MaxTokensPerPage: 100000})

	f.run(t)
	if len(f.model.bodies) == 0 {
		t.Fatal("no review call")
	}
	for _, body := range f.model.bodies {
		if got := maxTokensSent(t, body); got <= DefaultMaxTokensPerPage {
			t.Errorf("max_tokens = %d, want the KnowledgeBase's limit to reach review", got)
		}
	}
}

func TestLimitsDefaults(t *testing.T) {
	for _, tt := range []struct {
		limits        *v1alpha1.Limits
		pages, tokens int
	}{
		{nil, 10, 16000},
		{&v1alpha1.Limits{}, 10, 16000},
		{&v1alpha1.Limits{MaxPages: 3}, 3, 16000},
		{&v1alpha1.Limits{MaxTokensPerPage: 24000}, 10, 24000},
	} {
		kb := knowledgeBase("kb", "acme/kb")
		kb.Spec.Limits = tt.limits
		if pages, tokens := limits(kb); pages != tt.pages || tokens != tt.tokens {
			t.Errorf("limits(%+v) = %d, %d, want %d, %d", tt.limits, pages, tokens, tt.pages, tt.tokens)
		}
	}
}

package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"k8s.io/apimachinery/pkg/types"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

const (
	secretA = "webhook-secret-of-kb-a"
	secretB = "webhook-secret-of-kb-b"
)

type queueRecorder struct {
	mu  sync.Mutex
	got []string
}

func (q *queueRecorder) add(nn types.NamespacedName) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.got = append(q.got, nn.String())
}

func (q *queueRecorder) items() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Sorted(slices.Values(q.got))
}

// webhookFixture has knowledge bases kb-a (acme/kb-a) and kb-b (acme/kb-b),
// Sources of acme/api in both and a Source of acme/web in kb-a.
func webhookFixture(t *testing.T) (*Webhook, *queueRecorder) {
	t.Helper()
	now := time.Now()
	c := newClient(t,
		knowledgeBase("kb-a", "acme/kb-a"), knowledgeBase("kb-b", "acme/kb-b"),
		secret("kb-a-webhook", map[string]string{v1alpha1.SecretKeyWebhook: secretA}),
		secret("kb-b-webhook", map[string]string{v1alpha1.SecretKeyWebhook: secretB}),
		newSource("api-a", "acme/api", "kb-a", now), newSource("api-b", "Acme/API", "kb-b", now),
		newSource("web-a", "acme/web", "kb-a", now),
	)
	q := &queueRecorder{}
	return &Webhook{Client: c, Secrets: c, Enqueue: q.add, Tracker: NewTracker(), Logger: testLogger(&syncBuffer{})}, q
}

func deliver(t *testing.T, w *Webhook, event, body, sig string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	if sig != "" {
		req.Header.Set("X-Hub-Signature-256", sig)
	}
	rr := httptest.NewRecorder()
	w.ServeHTTP(rr, req)
	return rr.Code
}

const mergedPR = `{"action":"closed","repository":{"full_name":"acme/api","default_branch":"main"},
"pull_request":{"merged":true,"merged_at":"2026-11-22T10:00:00Z","base":{"ref":"main"}},"sender":{"login":"dev"}}`

func TestWebhookEnqueuesOnlyTheMatchingSource(t *testing.T) {
	w, q := webhookFixture(t)
	if code := deliver(t, w, "pull_request", mergedPR, Sign([]byte(secretA), []byte(mergedPR))); code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	if got := q.items(); !slices.Equal(got, []string{"team/api-a"}) {
		t.Fatalf("enqueued %v, want only team/api-a", got)
	}
	if at, ok := w.Tracker.proposed("team/api-a"); !ok || !at.Equal(time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("merge time = %v, %v", at, ok)
	}

	w, q = webhookFixture(t)
	push := `{"ref":"refs/heads/main","repository":{"full_name":"acme/api","default_branch":"main"},"sender":{"login":"dev"}}`
	if code := deliver(t, w, "push", push, Sign([]byte(secretB), []byte(push))); code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	if got := q.items(); !slices.Equal(got, []string{"team/api-b"}) {
		t.Fatalf("enqueued %v, want only team/api-b", got)
	}
}

func TestWebhookRejectsBadSignatures(t *testing.T) {
	for name, sig := range map[string]string{
		"missing":      "",
		"wrong secret": Sign([]byte("not-a-configured-secret"), []byte(mergedPR)),
		"malformed":    "sha256=nothex",
		"other body":   Sign([]byte(secretA), []byte(mergedPR+" ")),
	} {
		t.Run(name, func(t *testing.T) {
			w, q := webhookFixture(t)
			before := counter(t, metricEventsDropped, attribute.String(attrReason, DropSignature))
			if code := deliver(t, w, "pull_request", mergedPR, sig); code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", code)
			}
			if got := q.items(); len(got) != 0 {
				t.Fatalf("enqueued %v", got)
			}
			if after := counter(t, metricEventsDropped, attribute.String(attrReason, DropSignature)); after != before+1 {
				t.Fatalf("dropped{signature} = %d, want %d", after, before+1)
			}
		})
	}
}

func TestWebhookDrops(t *testing.T) {
	tests := []struct {
		name, event, body, reason string
		bots                      []string
	}{
		{"knowledge repo", "push", `{"ref":"refs/heads/main","repository":{"full_name":"acme/kb-a","default_branch":"main"},"sender":{"login":"dev"}}`, DropKnowledgeRepo, nil},
		{"own bot", "pull_request", strings.Replace(mergedPR, `"dev"`, `"okf-writer[bot]"`, 1), DropBot, []string{"okf-writer[bot]", "okf-review[bot]"}},
		{"push to another branch", "push", `{"ref":"refs/heads/feature","repository":{"full_name":"acme/api","default_branch":"main"},"sender":{"login":"dev"}}`, DropIgnored, nil},
		{"closed without merge", "pull_request", strings.Replace(mergedPR, `"merged":true`, `"merged":false`, 1), DropIgnored, nil},
		{"merged into another branch", "pull_request", strings.Replace(mergedPR, `"base":{"ref":"main"}`, `"base":{"ref":"release"}`, 1), DropIgnored, nil},
		{"ping", "ping", `{"zen":"hi","repository":{"full_name":"acme/api","default_branch":"main"}}`, DropIgnored, nil},
		{"no source", "push", `{"ref":"refs/heads/main","repository":{"full_name":"acme/other","default_branch":"main"}}`, DropNoSource, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, q := webhookFixture(t)
			w.Tracker.SetBots("team/kb-a", tt.bots)
			before := counter(t, metricEventsDropped, attribute.String(attrReason, tt.reason))
			if code := deliver(t, w, tt.event, tt.body, Sign([]byte(secretA), []byte(tt.body))); code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202", code)
			}
			if got := q.items(); len(got) != 0 {
				t.Fatalf("enqueued %v", got)
			}
			if after := counter(t, metricEventsDropped, attribute.String(attrReason, tt.reason)); after != before+1 {
				t.Fatalf("dropped{%s} = %d, want %d", tt.reason, after, before+1)
			}
		})
	}
}

func TestWebhookBodyCap(t *testing.T) {
	w, q := webhookFixture(t)
	body := `{"pad":"` + strings.Repeat("x", MaxWebhookBody) + `"}`
	if code := deliver(t, w, "push", body, Sign([]byte(secretA), []byte(body))); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", code)
	}
	if len(q.items()) != 0 {
		t.Fatal("enqueued an oversized delivery")
	}
	req := httptest.NewRequest(http.MethodGet, "/webhook", bytes.NewReader(nil))
	rr := httptest.NewRecorder()
	w.ServeHTTP(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", rr.Code)
	}
}

// With a shared secret, the knowledge repo of kb-a is still a source of kb-b:
// the filters drop it for kb-a only.
func TestWebhookFiltersPerKnowledgeBase(t *testing.T) {
	now := time.Now()
	c := newClient(t,
		knowledgeBase("kb-a", "acme/kb-a"), knowledgeBase("kb-b", "acme/kb-b"),
		secret("kb-a-webhook", map[string]string{v1alpha1.SecretKeyWebhook: secretA}),
		secret("kb-b-webhook", map[string]string{v1alpha1.SecretKeyWebhook: secretA}),
		newSource("docs-a", "acme/kb-a", "kb-a", now), newSource("docs-b", "acme/kb-a", "kb-b", now),
	)
	q := &queueRecorder{}
	w := &Webhook{Client: c, Secrets: c, Enqueue: q.add, Tracker: NewTracker(), Logger: testLogger(&syncBuffer{})}
	push := `{"ref":"refs/heads/main","repository":{"full_name":"acme/kb-a","default_branch":"main"},"sender":{"login":"dev"}}`
	if code := deliver(t, w, "push", push, Sign([]byte(secretA), []byte(push))); code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	if got := q.items(); !slices.Equal(got, []string{"team/docs-b"}) {
		t.Fatalf("enqueued %v, want only team/docs-b", got)
	}

	w.Tracker.SetBots("team/kb-a", []string{"okf-writer[bot]"})
	w.Tracker.SetBots("team/kb-b", []string{"okf-writer[bot]"})
	q.got = nil
	bot := strings.Replace(push, `"dev"`, `"okf-writer[bot]"`, 1)
	if code := deliver(t, w, "push", bot, Sign([]byte(secretA), []byte(bot))); code != http.StatusAccepted || len(q.items()) != 0 {
		t.Fatalf("status %d, enqueued %v: a bot of every matching knowledge base must drop", code, q.items())
	}
}

// tickedPR is the event of a person who ticks the rebuild box of the bot PR
// for acme/api in acme/kb-a. The body has the line endings of a client that
// sends CRLF.
const tickedPR = `{"action":"edited","repository":{"full_name":"acme/kb-a","default_branch":"main"},
"pull_request":{"state":"open","merged":false,"body":"intro\r\n\r\n- [x] <!-- okf:rebase -->Rebuild\r\n\r\n<!-- okf:range 1..2 -->\r\n### acme/api\r\n",
"base":{"ref":"main"},"head":{"ref":"okf/acme/api","repo":{"full_name":"acme/kb-a"}}},"sender":{"login":"dev"}}`

func TestWebhookQueuesARebuild(t *testing.T) {
	for name, tc := range map[string]struct {
		secret, body, want string
	}{
		"kb-a":                {secretA, tickedPR, "team/api-a"},
		"kb-b, another case":  {secretB, strings.ReplaceAll(tickedPR, "acme/kb-a", "Acme/KB-b"), "team/api-b"},
		"capital X":           {secretA, strings.Replace(tickedPR, "[x]", "[X]", 1), "team/api-a"},
		"another source's PR": {secretA, strings.Replace(tickedPR, "okf/acme/api", "okf/Acme/Web", 1), "team/web-a"},
		"no sender":           {secretA, strings.Replace(tickedPR, `"dev"`, `""`, 1), "team/api-a"},
	} {
		t.Run(name, func(t *testing.T) {
			w, q := webhookFixture(t)
			w.Tracker.SetBots("team/kb-a", []string{"okf-writer[bot]"})
			if code := deliver(t, w, "pull_request", tc.body, Sign([]byte(tc.secret), []byte(tc.body))); code != http.StatusAccepted {
				t.Fatalf("status = %d", code)
			}
			if got := q.items(); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("enqueued %v, want only %s", got, tc.want)
			}
			if _, ok := w.Tracker.proposed(tc.want); ok {
				t.Error("a rebuild was recorded as a source merge")
			}
		})
	}
}

// Every condition of the exception counts on its own.
func TestWebhookDropsOtherEditsOfTheKnowledgeRepo(t *testing.T) {
	replace := func(old, new string) string {
		if !strings.Contains(tickedPR, old) {
			t.Fatalf("the payload has no %q", old)
		}
		return strings.Replace(tickedPR, old, new, 1)
	}
	bots := []string{"okf-writer[bot]", "okf-review[bot]"}
	unticked := strings.Replace(replace("[x]", "[ ]"), `"dev"`, `"okf-writer[bot]"`, 1)
	for name, tc := range map[string]struct {
		event, body string
		bots        []string
	}{
		"other event":              {"pull_request_review", tickedPR, bots},
		"other action":             {"pull_request", replace(`"edited"`, `"synchronize"`), bots},
		"closed PR":                {"pull_request", replace(`"open"`, `"closed"`), bots},
		"other base":               {"pull_request", replace(`"ref":"main"`, `"ref":"release"`), bots},
		"no default branch":        {"pull_request", strings.Replace(replace(`"default_branch":"main"`, `"default_branch":""`), `"ref":"main"`, `"ref":""`, 1), bots},
		"other head branch":        {"pull_request", replace("okf/acme/api", "feature/acme/api"), bots},
		"same branch of a fork":    {"pull_request", replace(`"repo":{"full_name":"acme/kb-a"}`, `"repo":{"full_name":"dev/kb-a"}`), bots},
		"deleted fork":             {"pull_request", replace(`"repo":{"full_name":"acme/kb-a"}`, `"repo":null`), bots},
		"box not ticked":           {"pull_request", replace("[x]", "[ ]"), bots},
		"ticked below a range":     {"pull_request", replace(`- [x] <!-- okf:rebase -->Rebuild\r\n\r\n<!-- okf:range 1..2 -->`, `<!-- okf:range 1..2 -->\r\n- [x] <!-- okf:rebase -->Rebuild`), bots},
		"writer bot":               {"pull_request", replace(`"dev"`, `"okf-writer[bot]"`), bots},
		"review bot":               {"pull_request", replace(`"dev"`, `"okf-review[bot]"`), bots},
		"own edit, bots not known": {"pull_request", unticked, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w, q := webhookFixture(t)
			w.Tracker.SetBots("team/kb-a", tc.bots)
			before := counter(t, metricEventsDropped, attribute.String(attrReason, DropKnowledgeRepo))
			if code := deliver(t, w, tc.event, tc.body, Sign([]byte(secretA), []byte(tc.body))); code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202", code)
			}
			if got := q.items(); len(got) != 0 {
				t.Fatalf("enqueued %v", got)
			}
			if after := counter(t, metricEventsDropped, attribute.String(attrReason, DropKnowledgeRepo)); after != before+1 {
				t.Errorf("dropped{knowledge_repo} = %d, want %d", after, before+1)
			}
		})
	}

	t.Run("bad signature", func(t *testing.T) {
		w, q := webhookFixture(t)
		if code := deliver(t, w, "pull_request", tickedPR, Sign([]byte("wrong"), []byte(tickedPR))); code != http.StatusUnauthorized || len(q.items()) != 0 {
			t.Fatalf("status = %d, enqueued %v", code, q.items())
		}
	})
	t.Run("no such Source", func(t *testing.T) {
		w, q := webhookFixture(t)
		body := replace("okf/acme/api", "okf/acme/other")
		if code := deliver(t, w, "pull_request", body, Sign([]byte(secretA), []byte(body))); code != http.StatusAccepted || len(q.items()) != 0 {
			t.Fatalf("status = %d, enqueued %v", code, q.items())
		}
	})
}

// The knowledge repo of kb-a is also a source of kb-b, with the same secret: a
// ticked box queues for kb-a only, and a merge still queues for kb-b only.
func TestWebhookRebuildPerKnowledgeBase(t *testing.T) {
	now := time.Now()
	c := newClient(t,
		knowledgeBase("kb-a", "acme/kb-a"), knowledgeBase("kb-b", "acme/kb-b"),
		secret("kb-a-webhook", map[string]string{v1alpha1.SecretKeyWebhook: secretA}),
		secret("kb-b-webhook", map[string]string{v1alpha1.SecretKeyWebhook: secretA}),
		newSource("api-a", "acme/api", "kb-a", now), newSource("api-b", "acme/api", "kb-b", now), newSource("docs-b", "acme/kb-a", "kb-b", now),
	)
	merged := strings.Replace(mergedPR, "acme/api", "acme/kb-a", 1)
	for body, want := range map[string]string{tickedPR: "team/api-a", merged: "team/docs-b"} {
		q := &queueRecorder{}
		w := &Webhook{Client: c, Secrets: c, Enqueue: q.add, Tracker: NewTracker(), Logger: testLogger(&syncBuffer{})}
		if code := deliver(t, w, "pull_request", body, Sign([]byte(secretA), []byte(body))); code != http.StatusAccepted {
			t.Fatalf("status = %d", code)
		}
		if got := q.items(); !slices.Equal(got, []string{want}) {
			t.Errorf("enqueued %v, want only %s", got, want)
		}
	}
}

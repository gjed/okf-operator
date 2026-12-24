package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	apimeta "k8s.io/apimachinery/pkg/api/meta"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/wif"
)

const (
	anthropicBase = "https://api.anthropic.com/v1"
	testJWT       = "eyJ-serviceaccount-jwt-0123456789"
)

// anthropicStub is the Claude API: the token exchange and the model endpoint.
type anthropicStub struct {
	*modelStub
	mu        sync.Mutex
	exchanged []string // rule IDs, in order
	auths     []string // Authorization of each model request
	deny      string   // rule ID whose exchange is refused
}

// toStub sends requests for api.anthropic.com to the stub.
type toStub struct{ url string }

func (s toStub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == "https" && r.URL.Host == "api.anthropic.com" {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(s.url, "http://")
	}
	return http.DefaultTransport.RoundTrip(r)
}

func accessToken(rule string) string { return "sk-ant-oat01-" + rule + "-access" }

// useAnthropic points r's runner at a stub Claude API whose model endpoint
// answers with chat.
func useAnthropic(t *testing.T, r *SourceReconciler, chat func(*http.Request) (int, string)) *anthropicStub {
	t.Helper()
	a := &anthropicStub{}
	var last string // body of the exchange being answered
	a.modelStub = newModel(t, func(req *http.Request) (int, string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if req.URL.Path != "/v1/oauth/token" {
			a.auths = append(a.auths, req.Header.Get("Authorization"))
			return chat(req)
		}
		a.modelStub.mu.Lock()
		last = a.bodies[len(a.bodies)-1]
		a.modelStub.mu.Unlock()
		var body struct {
			Rule string `json:"federation_rule_id"`
		}
		_ = json.Unmarshal([]byte(last), &body)
		a.exchanged = append(a.exchanged, body.Rule)
		if body.Rule == a.deny {
			return http.StatusUnauthorized, `{"error":"Authentication failed","request":` + last + `}`
		}
		return http.StatusOK, `{"access_token":"` + accessToken(body.Rule) + `","expires_in":3600}`
	})
	runner := r.Pipeline.(*Runner)
	hc := &http.Client{Transport: toStub{a.URL}}
	runner.ModelHTTP = hc
	runner.Federation = &wif.Cache{HTTP: hc, Assertion: func(context.Context, string) (string, error) { return testJWT, nil }}
	return a
}

// setModels edits the writer and reviewer models of the KnowledgeBase.
func setModels(t *testing.T, r *SourceReconciler, edit func(writer, reviewer *v1alpha1.Model)) {
	t.Helper()
	kb := &v1alpha1.KnowledgeBase{}
	if err := r.Client.Get(context.Background(), keyOf("kb"), kb); err != nil {
		t.Fatal(err)
	}
	edit(&kb.Spec.Writer.Model, &kb.Spec.Reviewer.Model)
	if err := r.Client.Update(context.Background(), kb); err != nil {
		t.Fatal(err)
	}
}

func federate(m *v1alpha1.Model, rule string) {
	m.BaseURL, m.APIKeySecretRef = anthropicBase, nil
	m.Federation = &v1alpha1.Federation{RuleID: rule, OrganizationID: "org"}
}

func TestRunnerFederatedWriterAndKeyedReviewer(t *testing.T) {
	f := newRereview(t, "behind", "clean", 0)
	a := useAnthropic(t, f.r, pageReply)
	reviewerKey := "sk-reviewer-model-key-0123456789"
	if err := f.r.Client.Create(context.Background(), secret("kb-review-key", map[string]string{v1alpha1.SecretKeyAPIKey: reviewerKey})); err != nil {
		t.Fatal(err)
	}
	var auth []string
	f.model.Config.Handler = recordAuth(&auth, f.model.Config.Handler)
	setModels(t, f.r, func(writer, reviewer *v1alpha1.Model) {
		federate(writer, "fdrl_writer")
		reviewer.APIKeySecretRef = &v1alpha1.SecretRef{Name: "kb-review-key"}
	})
	f.fake.SetFile("acme/kb", "main", "product/news.md", "---\ntype: concept\n---\n# News\n")
	f.remember(f.old)

	f.run(t)
	f.approvedHead(t)
	if !slices.Equal(a.exchanged, []string{"fdrl_writer"}) || len(a.auths) != 0 {
		t.Errorf("exchanged %v, %d model calls with the writer's token; want one exchange and none", a.exchanged, len(a.auths))
	}
	if len(auth) == 0 || slices.ContainsFunc(auth, func(h string) bool { return h != "Bearer "+reviewerKey }) {
		t.Errorf("reviewer requests carried %v, want the reviewer key only", auth)
	}
}

func recordAuth(into *[]string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*into = append(*into, r.Header.Get("Authorization"))
		next.ServeHTTP(w, r)
	})
}

func TestRunnerFederatedWriterAndReviewerWithTheirOwnBlocks(t *testing.T) {
	verdict := func(*http.Request) (int, string) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]string{"role": "assistant", "content": rrVerdict}, "finish_reason": "stop",
		}}})
		return http.StatusOK, string(b)
	}
	for _, deny := range []string{"", "fdrl_reviewer"} {
		t.Run("deny="+deny, func(t *testing.T) {
			f := newRereview(t, "behind", "clean", 0)
			a := useAnthropic(t, f.r, verdict)
			a.deny = deny
			setModels(t, f.r, func(writer, reviewer *v1alpha1.Model) {
				federate(writer, "fdrl_writer")
				federate(reviewer, "fdrl_reviewer")
			})
			f.fake.SetFile("acme/kb", "main", "product/news.md", "---\ntype: concept\n---\n# News\n")
			f.remember(f.old)

			st := runSource(t, f.r)
			if want := []string{"fdrl_writer", "fdrl_reviewer"}; !slices.Equal(a.exchanged, want) {
				t.Fatalf("exchanged %v, want %v (status %+v)", a.exchanged, want, st)
			}
			if deny != "" {
				if !strings.HasPrefix(st.LastError, "review: ") || len(a.auths) != 0 {
					t.Fatalf("status %q after %d model calls, want a review failure and none", st.LastError, len(a.auths))
				}
				return
			}
			want := "Bearer " + accessToken("fdrl_reviewer")
			if st.LastError != "" || len(a.auths) == 0 || slices.ContainsFunc(a.auths, func(h string) bool { return h != want }) {
				t.Fatalf("status %q, reviewer requests %v, want %s", st.LastError, a.auths, want)
			}
		})
	}
}

// A model that cannot get its credential fails the run at credentials, before
// any model or GitHub request.
func TestRunnerFederationCredentialFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		edit      func(*v1alpha1.Model)
		deny      string
		noCache   bool
		want      string
		exchanges int
	}{
		"denied": {deny: "fdrl_writer", want: "HTTP 401", exchanges: 1},
		"both credentials": {
			edit: func(m *v1alpha1.Model) { m.APIKeySecretRef = &v1alpha1.SecretRef{Name: "kb-writer-key"} },
			want: "both apiKeySecretRef and federation",
		},
		"foreign host": {
			edit: func(m *v1alpha1.Model) { m.BaseURL = "https://api.anthropic.com.example.org/v1" },
			want: "must be on https://api.anthropic.com",
		},
		"plain HTTP": {
			edit: func(m *v1alpha1.Model) { m.BaseURL = "http://api.anthropic.com/v1" },
			want: "must be on https://api.anthropic.com",
		},
		"other port": {
			edit: func(m *v1alpha1.Model) { m.BaseURL = "https://api.anthropic.com:8443/v1" },
			want: "must be on https://api.anthropic.com",
		},
		"controller not set up": {noCache: true, want: "OKF_POD_NAMESPACE and OKF_SERVICE_ACCOUNT"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t, pageReply)
			fake, _, _, r, _, _ := newRunFixture(t, m, 0)
			a := useAnthropic(t, r, pageReply)
			a.deny = tc.deny
			if tc.noCache {
				r.Pipeline.(*Runner).Federation = nil
			}
			setModels(t, r, func(writer, _ *v1alpha1.Model) {
				federate(writer, "fdrl_writer")
				if tc.edit != nil {
					tc.edit(writer)
				}
			})
			st := runSource(t, r)
			cond := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionReady)
			if cond == nil || cond.Reason != "CredentialsFailed" || !strings.Contains(st.LastError, tc.want) {
				t.Fatalf("status = %+v, want CredentialsFailed with %q", st, tc.want)
			}
			if len(a.exchanged) != tc.exchanges || len(a.auths) != 0 || m.calls != 0 || len(fake.Requests()) != 0 {
				t.Errorf("%d exchanges, %d and %d model calls, %d GitHub requests", len(a.exchanged), len(a.auths), m.calls, len(fake.Requests()))
			}
		})
	}
}

// A token the model endpoint refuses is not used again: the next run
// exchanges a new one.
func TestRunnerDropsARefusedToken(t *testing.T) {
	for status, want := range map[int]int{http.StatusUnauthorized: 2, http.StatusForbidden: 2, http.StatusBadRequest: 1} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			m := newModel(t, pageReply)
			fake, _, _, r, _, _ := newRunFixture(t, m, 0)
			fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", runBase+"\n")
			a := useAnthropic(t, r, func(*http.Request) (int, string) { return status, `{"error":"no"}` })
			setModels(t, r, func(writer, _ *v1alpha1.Model) { federate(writer, "fdrl_writer") })
			runSource(t, r)
			runSource(t, r)
			if len(a.auths) != 2 || len(a.exchanged) != want {
				t.Errorf("%d model calls and %d exchanges, want 2 and %d", len(a.auths), len(a.exchanged), want)
			}
		})
	}
}

// The ServiceAccount token and the access token never reach logs, events,
// status or spans, when the exchange or the model endpoint echoes the request,
// also in a run that uses the cached token.
func TestFederationTokensNeverLeak(t *testing.T) {
	m := newModel(t, pageReply)
	fake, _, _, r, logs, runLogs := newRunFixture(t, m, 0)
	fake.SetFile("acme/kb", "kb-state", "cursors/acme/api", runBase+"\n")
	a := useAnthropic(t, r, func(req *http.Request) (int, string) {
		return http.StatusBadRequest, `{"error":"bad token ` + req.Header.Get("Authorization") + `"}`
	})
	setModels(t, r, func(writer, _ *v1alpha1.Model) { federate(writer, "fdrl_writer") })
	spans.Reset()

	var statuses strings.Builder
	run := func(stage string) {
		t.Helper()
		st := runSource(t, r)
		if !strings.HasPrefix(st.LastError, stage+": ") || !strings.Contains(st.LastError, "[REDACTED]") {
			t.Fatalf("status = %q, want a %s failure with an echoed token", st.LastError, stage)
		}
		b, _ := json.Marshal(st)
		statuses.Write(b)
	}
	a.deny = "fdrl_writer"
	run(StageCredentials)
	a.deny = ""
	run(StageWrite)
	run(StageWrite)
	if len(a.exchanged) != 2 || len(a.auths) != 2 || a.auths[1] != "Bearer "+accessToken("fdrl_writer") {
		t.Fatalf("%d exchanges, model requests %v: want the second write run on the cached token", len(a.exchanged), a.auths)
	}

	var spanText strings.Builder
	for _, s := range spans.Ended() {
		spanText.WriteString(s.Status().Description)
		for _, kv := range s.Attributes() {
			spanText.WriteString(kv.Value.String())
		}
		for _, e := range s.Events() {
			for _, kv := range e.Attributes {
				spanText.WriteString(kv.Value.String())
			}
		}
	}
	for sink, text := range map[string]string{
		"logs":   logs.String() + runLogs.String(),
		"events": strings.Join(drainEvents(r), "\n"),
		"status": statuses.String(),
		"spans":  spanText.String(),
	} {
		for name, v := range map[string]string{"ServiceAccount token": testJWT, "access token": accessToken("fdrl_writer")} {
			if strings.Contains(text, v) {
				t.Errorf("%s leaked into %s", name, sink)
			}
		}
	}
}

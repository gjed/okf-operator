package controller

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gjed/okf-operator/internal/github/githubtest"
)

// respell gives the Source another capitalisation of its repo than the routing
// map has, which names the bot branch, the cursor and the declined file.
func respell(t *testing.T, r *SourceReconciler) {
	t.Helper()
	s := getSource(t, r, "api")
	s.Spec.Repository = "Acme/API"
	if err := r.Client.Update(context.Background(), s); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerUsesTheRoutingMapsSpelling(t *testing.T) {
	t.Run("open bot PR", func(t *testing.T) {
		f := newMovedRun(t)
		n := f.openBotPR("clean")
		old := f.fake.Ref("acme/kb", botBranch)
		respell(t, f.r)
		_, st := f.run(t)
		if prs := f.fake.PullRequests("acme/kb"); len(prs) != 1 || st.LastPR == nil || st.LastPR.Number != n {
			t.Fatalf("status = %+v, pulls = %+v, want PR #%d updated", st, prs, n)
		}
		if p := f.fake.Parents("acme/kb", f.fake.Ref("acme/kb", botBranch)); !slices.Equal(p, []string{old}) {
			t.Errorf("parents = %v, want the PR's old head %s", p, old)
		}
		if c := cursorOf(f.fake); c != f.head+"\n" {
			t.Errorf("cursor = %q, want the source head", c)
		}
	})
	t.Run("conflicting bot PR", func(t *testing.T) {
		fake, _, r, _, _ := botPRFixture(t, "", "dirty")
		fake.SetFile("acme/kb", "main", runPagePath, humanPage)
		want := []string{fake.Ref("acme/kb", "main"), fake.Ref("acme/kb", botBranch)}
		respell(t, r)
		// The fake serves no PR files, so the gate after the repair fails.
		st := runSource(t, r)
		if p := fake.Parents("acme/kb", fake.Ref("acme/kb", botBranch)); !slices.Equal(p, want) {
			t.Errorf("parents = %v, want %v (status %+v)", p, want, st)
		}
	})
	t.Run("declined bot PR", func(t *testing.T) {
		f := newMovedRun(t)
		from, to := strings.Repeat("1", 40), strings.Repeat("2", 40)
		n := f.fake.AddPullRequest("acme/kb", githubtest.PullRequest{
			Head: botBranch, Base: "main", State: "closed", Body: "<!-- okf:range " + from + ".." + to + " -->\n",
		})
		respell(t, f.r)
		f.run(t)
		want := strconv.Itoa(n) + " " + from + " " + to + "\n"
		if got := f.fake.Files("acme/kb", "kb-state")[DeclinedPath("acme/api")]; got != want {
			t.Errorf("declined file = %q, want %q", got, want)
		}
	})
}

// Without a valid routing map a run only dismisses the review App's approvals
// of superseded heads.
func TestRunnerOnlyDismissesWithoutARoutingMap(t *testing.T) {
	f := newMovedRun(t)
	n := f.openBotPR("behind")
	approveOldHead(f.fake, n, f.fake.Ref("acme/kb", botBranch))
	f.fake.AddPullRequest("acme/kb", githubtest.PullRequest{
		Head: botBranch, Base: "main", State: "closed", Body: "<!-- okf:range .." + strings.Repeat("1", 40) + " -->\n",
	})
	f.fake.SetFile("acme/kb", "main", ".kb/routing.yaml", "version: 2\n")
	_, st := f.run(t)
	if !strings.HasPrefix(st.LastError, "routing: ") {
		t.Errorf("status = %+v, want a failure at the routing stage", st)
	}
	for _, w := range f.fake.Writes() {
		if !strings.HasSuffix(w, "/access_tokens") && !strings.HasSuffix(w, "/dismissals") {
			t.Errorf("the run wrote: %s", w)
		}
	}
	if got := reviewStates(f.fake, n); got[1] != "APPROVED" || got[2] != "APPROVED" || got[3] != "DISMISSED" {
		t.Errorf("review states = %v, want only the review App's approval of another commit dismissed", got)
	}
}

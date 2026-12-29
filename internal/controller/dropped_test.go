package controller

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gjed/okf-operator/api/v1alpha1"
)

var bigDropped = []v1alpha1.DroppedPage{{Path: bigPage, Reason: "over_budget", MaxTokensPerPage: DefaultMaxTokensPerPage}}

// A plan run drops the over-budget page, proposes the other and advances the
// cursor. The drop is recorded although the run then fails in gate, and a
// later plan run keeps it, with the limit it was dropped over.
func TestRunnerPlanDropsAnOverBudgetPage(t *testing.T) {
	fake, m, r, runLogs, head := overBudgetFixture(t, 0)

	// The fake serves no PR for the gate, so the run fails there.
	st := runSource(t, r)
	if !strings.HasPrefix(st.LastError, "gate: ") || st.LastCursor != head || cursorOf(fake) != head+"\n" {
		t.Fatalf("status = %+v, cursor %q\n%s", st, cursorOf(fake), runLogs.String())
	}
	if !slices.Equal(st.DroppedPages, bigDropped) {
		t.Fatalf("droppedPages = %+v", st.DroppedPages)
	}
	if got := fake.Files("acme/kb", "okf/acme/api"); !strings.Contains(got[runPagePath], "Package a.") || got[bigPage] != fake.Files("acme/kb", "main")[bigPage] {
		t.Fatalf("bot branch page = %q", got[runPagePath])
	}
	if m.calls != 1 {
		t.Errorf("model calls = %d, want 1", m.calls)
	}
	if ev := strings.Join(drainEvents(r), "\n"); !strings.Contains(ev, "dropped "+bigPage+" (over_budget)") {
		t.Errorf("events = %q", ev)
	}

	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: DefaultMaxTokensPerPage - 1})
	fake.SetFile("acme/api", "main", "src/a.go", "package a // v2\n")
	next := fake.Ref("acme/api", "main")
	fake.SetRepo("acme/api", "main", next)
	fake.SetCompare("acme/api", head, next, []byte(`{"status":"ahead","files":[
		{"filename":"src/a.go","status":"modified","changes":2,"patch":"@@ -1 +1 @@\n-package a\n+package a // v2\n"}]}`))
	st = runSource(t, r)
	if st.LastRunMode != v1alpha1.ModePlan || st.LastCursor != next || !slices.Equal(st.DroppedPages, bigDropped) {
		t.Fatalf("later plan run: status = %+v\n%s", st, runLogs.String())
	}
}

// A reconcile run with an over-budget page succeeds, the next one plans the
// page again, and one under a higher limit clears the list.
func TestRunnerReconcileDropsAndClears(t *testing.T) {
	fake, m, r, runLogs, head := overBudgetFixture(t, 8*24*time.Hour)

	st := runSource(t, r)
	if st.LastError != "" || st.LastRunMode != v1alpha1.ModeReconcile || st.LastReconcileTime == nil || st.LastCursor != head {
		t.Fatalf("status = %+v\n%s", st, runLogs.String())
	}
	if !slices.Equal(st.DroppedPages, bigDropped) || cursorOf(fake) != head+"\n" {
		t.Fatalf("droppedPages = %+v, cursor %q", st.DroppedPages, cursorOf(fake))
	}
	first := st.LastReconcileTime.Time

	later := time.Now().Add(8 * 24 * time.Hour)
	r.Now = func() time.Time { return later }
	st = runSource(t, r)
	if st.LastRunMode != v1alpha1.ModeReconcile || !st.LastReconcileTime.After(first) || !slices.Equal(st.DroppedPages, bigDropped) {
		t.Fatalf("second reconcile: status = %+v\n%s", st, runLogs.String())
	}
	if n := strings.Count(runLogs.String(), "page over the token budget"); n != 2 {
		t.Errorf("over-budget warnings = %d, want one per reconcile", n)
	}

	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 100000})
	calls := m.calls
	later = later.Add(8 * 24 * time.Hour)
	st = runSource(t, r)
	if st.LastRunMode != v1alpha1.ModeReconcile || len(st.DroppedPages) != 0 || m.calls == calls {
		t.Fatalf("third reconcile: status = %+v\n%s", st, runLogs.String())
	}
	if got := maxTokensSent(t, m.bodies[len(m.bodies)-1]); got <= DefaultMaxTokensPerPage {
		t.Errorf("max_tokens = %d, want the KnowledgeBase's limit to reach write", got)
	}
}

// A reconcile that dropped a page is followed by another one as soon as the
// limit is raised, long before the schedule: it writes the page if it fits.
func TestRunnerRaisedLimitRetriesTheDroppedPage(t *testing.T) {
	fake, m, r, runLogs, _ := overBudgetFixture(t, 8*24*time.Hour)
	// About 23000 tokens.
	fake.SetFile("acme/kb", "main", bigPage, strings.Replace(runOldPage, "src/a.go", "big/b.go", 1)+strings.Repeat("A long line of the page.\n", 1320))
	at := time.Now().Truncate(time.Second)
	r.Now = func() time.Time { return at }
	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 16000})
	if st := runSource(t, r); st.LastRunMode != v1alpha1.ModeReconcile || st.LastError != "" || !slices.Equal(st.DroppedPages, bigDropped) {
		t.Fatalf("first reconcile: status = %+v\n%s", st, runLogs.String())
	}

	// Raised, but not enough: dropped again with the new limit, which makes
	// nothing due by itself.
	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 16001})
	at = at.Add(time.Hour)
	want := []v1alpha1.DroppedPage{{Path: bigPage, Reason: "over_budget", MaxTokensPerPage: 16001}}
	if st := runSource(t, r); st.LastRunMode != v1alpha1.ModeReconcile || st.LastError != "" || !slices.Equal(st.DroppedPages, want) {
		t.Fatalf("reconcile under 16001: status = %+v\n%s", st, runLogs.String())
	}
	at = at.Add(time.Hour)
	if st := runSource(t, r); st.LastRunMode != v1alpha1.ModePlan || !slices.Equal(st.DroppedPages, want) {
		t.Fatalf("run with an unchanged limit: status = %+v\n%s", st, runLogs.String())
	}

	setLimits(t, r, v1alpha1.Limits{MaxTokensPerPage: 24000})
	at = at.Add(time.Hour)
	calls := m.calls
	st := runSource(t, r)
	if st.LastRunMode != v1alpha1.ModeReconcile || st.LastError != "" || len(st.DroppedPages) != 0 || !st.LastReconcileTime.Time.Equal(at) {
		t.Fatalf("reconcile under 24000: status = %+v\n%s", st, runLogs.String())
	}
	if got := fake.Files("acme/kb", "okf/acme/api")[bigPage]; m.calls != calls+1 || !strings.Contains(got, "Package a.") {
		t.Fatalf("model calls %d, page = %.200q", m.calls-calls, got)
	}
	at = at.Add(time.Hour)
	if st = runSource(t, r); st.LastRunMode != v1alpha1.ModePlan {
		t.Fatalf("run after it: status = %+v", st)
	}
}

// Drops of a run that fails in propose are not recorded: the next run plans
// the same pages again.
func TestRunnerFailedProposeRecordsNoDrops(t *testing.T) {
	fake, _, r, _, _ := overBudgetFixture(t, 8*24*time.Hour)
	fake.FailStatus["POST /repos/acme/kb/pulls"] = 502

	st := runSource(t, r)
	if !strings.HasPrefix(st.LastError, "propose: ") || len(st.DroppedPages) != 0 {
		t.Fatalf("status = %+v", st)
	}
	if ev := strings.Join(drainEvents(r), "\n"); strings.Contains(ev, "dropped") {
		t.Errorf("events = %q", ev)
	}
}

// A conflicting page over the budget keeps the default branch's version and
// is recorded as dropped.
func TestRunnerRecordsDropsOfARegeneration(t *testing.T) {
	f := newRereview(t, "dirty", "clean", 0)
	f.fake.SetFile("acme/kb", "main", runPagePath, humanPage+strings.Repeat("A long line of the page.\n", 2500))

	f.run(t)
	st := getSource(t, f.r, "api").Status
	if want := []v1alpha1.DroppedPage{{Path: runPagePath, Reason: "over_budget", MaxTokensPerPage: DefaultMaxTokensPerPage}}; !slices.Equal(st.DroppedPages, want) {
		t.Fatalf("droppedPages = %+v", st.DroppedPages)
	}
	if got := f.fake.Files("acme/kb", "okf/acme/api")[runPagePath]; got != f.fake.Files("acme/kb", "main")[runPagePath] {
		t.Errorf("conflicting page is not the default branch's version: %.200q", got)
	}
}

// The repair is pushed before the PR body is edited, so its drops are recorded
// although the edit fails.
func TestRunnerRecordsDropsWhenTheRepairNoteFails(t *testing.T) {
	f := newRereview(t, "dirty", "clean", 0)
	f.fake.SetFile("acme/kb", "main", runPagePath, humanPage+strings.Repeat("A long line of the page.\n", 2500))
	f.fake.FailStatus["PATCH /repos/acme/kb/pulls/"+strconv.Itoa(f.n)] = 502

	st := runSource(t, f.r)
	if !strings.HasPrefix(st.LastError, "repair: ") || f.fake.Ref("acme/kb", "okf/acme/api") == f.old {
		t.Fatalf("status = %+v", st)
	}
	if want := []v1alpha1.DroppedPage{{Path: runPagePath, Reason: "over_budget", MaxTokensPerPage: DefaultMaxTokensPerPage}}; !slices.Equal(st.DroppedPages, want) {
		t.Fatalf("droppedPages = %+v", st.DroppedPages)
	}
}

func TestEventNote(t *testing.T) {
	long := "x" + strings.Repeat("é", 600)
	if got := eventNote(long); len(got) != 1023 || !utf8.ValidString(got) || !strings.HasPrefix(long, got) {
		t.Errorf("eventNote cut to %d bytes: %q", len(got), got)
	}
	if got := eventNote("short"); got != "short" {
		t.Errorf("eventNote(short) = %q", got)
	}
}

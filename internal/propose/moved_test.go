package propose

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gjed/okf-operator/internal/github/githubtest"
	"github.com/gjed/okf-operator/internal/write"
)

const testBotBranch = "okf/acme/api"

// openBotPR opens a bot PR that changed docs/b.md and moves the checkout to
// its head. It returns the PR's number.
func (f *fixture) openBotPR(t *testing.T) int {
	t.Helper()
	f.fake.Branch(testKB, "main", testBotBranch)
	f.fake.SetFile(testKB, testBotBranch, "docs/b.md", "earlier\n")
	f.base = f.fake.Ref(testKB, testBotBranch)
	f.checkout(t, with(map[string]string{"docs/b.md": "earlier\n", "docs/a.md": pageANew}))
	return f.fake.AddPullRequest(testKB, githubtest.PullRequest{Title: "t", Body: "intro\n", Head: testBotBranch, Base: "main", State: "open"})
}

// mergeBotPR squashes the PR of openBotPR into main.
func (f *fixture) mergeBotPR(n int) {
	f.fake.SetFile(testKB, "main", "docs/b.md", "earlier\n")
	f.fake.SetPullState(testKB, n, "closed", "2026-12-30T10:00:00Z")
}

// nothingToCommit makes the report and the checkout hold no new page.
func (f *fixture) nothingToCommit(t *testing.T) {
	t.Helper()
	f.checkout(t, baseFiles)
	f.rep.Pages[0].Result = write.ResultUnchanged
}

// A head that moved without touching the plan's pages or .kb/ becomes the
// parent of the new commit, whatever moved it.
func TestRunKeepsPagesOnAMovedHead(t *testing.T) {
	cases := map[string]struct {
		move   func(t *testing.T, f *fixture)
		target string // branch whose head is the parent
		action string
		pulls  int
		want   map[string]string
	}{
		"unrelated merge on the default branch": {func(_ *testing.T, f *fixture) {
			f.fake.SetFile(testKB, "main", "docs/new.md", "x")
		}, "main", ActionOpened, 1, map[string]string{"docs/a.md": pageANew, "docs/new.md": "x"}},
		"own PR merged": {func(t *testing.T, f *fixture) {
			f.mergeBotPR(f.openBotPR(t))
		}, "main", ActionOpened, 2, map[string]string{"docs/a.md": pageANew, "docs/b.md": "earlier\n"}},
		"unrelated push to the open PR": {func(t *testing.T, f *fixture) {
			f.openBotPR(t)
			f.fake.SetFile(testKB, testBotBranch, "docs/new.md", "x")
		}, testBotBranch, ActionUpdated, 1, map[string]string{"docs/a.md": pageANew, "docs/b.md": "earlier\n", "docs/new.md": "x"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			tc.move(t, f)
			target := f.fake.Ref(testKB, tc.target)
			res, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
			if err != nil {
				t.Fatal(err)
			}
			head, pulls := f.fake.Ref(testKB, testBotBranch), f.fake.PullRequests(testKB)
			if res.Action != tc.action || res.Commit != head || !res.HeadMoved || !res.CursorAdvanced ||
				len(pulls) != tc.pulls || pulls[len(pulls)-1].State != "open" || res.PR.Number != pulls[len(pulls)-1].Number {
				t.Fatalf("result = %+v, pulls = %+v", res, pulls)
			}
			if p := f.fake.Parents(testKB, head); !slices.Equal(p, []string{target}) {
				t.Errorf("parents = %v, want the new head %s", p, target)
			}
			if got := f.fake.Files(testKB, head); !mapsEqual(got, with(tc.want)) {
				t.Errorf("committed files = %v", got)
			}
			if c := f.cursor(); c != testTo+"\n" {
				t.Errorf("cursor = %q, want to", c)
			}
			if doc, err := json.Marshal(res); err != nil || strings.Contains(strings.ToLower(string(doc)), "moved") {
				t.Errorf("result document = %s, %v: want no trace of the moved head", doc, err)
			}
		})
	}
}

func TestRunNothingToCommitOnAMovedHead(t *testing.T) {
	f := newFixture(t)
	f.nothingToCommit(t)
	f.fake.SetFile(testKB, "main", "docs/new.md", "x")
	res, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionNone || !res.HeadMoved || !res.CursorAdvanced || f.cursor() != testTo+"\n" || len(f.fake.PullRequests(testKB)) != 0 {
		t.Fatalf("result = %+v, cursor = %q", res, f.cursor())
	}
}

// Any change to a page of the plan or under .kb/ refuses the run before the
// first write.
func TestRunRefusesAMovedHead(t *testing.T) {
	onMain := func(path string) func(*testing.T, *fixture) {
		return func(_ *testing.T, f *fixture) { f.fake.SetFile(testKB, "main", path, "moved\n") }
	}
	cases := map[string]func(t *testing.T, f *fixture){
		"changed page":   onMain("docs/a.md"),
		"unchanged page": onMain("docs/b.md"),
		"dropped page":   onMain("docs/c.md"),
		"removed page":   func(_ *testing.T, f *fixture) { f.fake.DeleteFile(testKB, "main", "docs/a.md") },
		"created page exists": func(t *testing.T, f *fixture) {
			f.addCreate(t)
			f.fake.SetFile(testKB, "main", "docs/services/new.md", "moved\n")
		},
		"file changed under .kb": onMain(".kb/routing.yaml"),
		"file added under .kb":   onMain(".kb/templates/concept.md"),
		"file removed under .kb": func(_ *testing.T, f *fixture) { f.fake.DeleteFile(testKB, "main", ".kb/routing.yaml") },
		"nothing to commit": func(t *testing.T, f *fixture) {
			f.nothingToCommit(t)
			f.fake.SetFile(testKB, "main", "docs/a.md", "moved\n")
		},
		"own PR merged with another version of a page": func(t *testing.T, f *fixture) {
			f.mergeBotPR(f.openBotPR(t))
			f.fake.SetFile(testKB, "main", "docs/b.md", "moved\n")
		},
	}
	for name, move := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			move(t, f)
			_, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
			want := "no bot PR is open: check out main at " + f.fake.Ref(testKB, "main") + " and re-run write, not " + f.base
			if !errors.Is(err, ErrHeadMoved) || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want ErrHeadMoved with %q", err, want)
			}
			assertNoWrites(t, f)
			if c := f.cursor(); c != testFrom+"\n" {
				t.Fatalf("cursor = %q, want from", c)
			}
		})
	}
	t.Run("page changed on the open PR", func(t *testing.T) {
		f := newFixture(t)
		n := f.openBotPR(t)
		f.fake.SetFile(testKB, testBotBranch, "docs/a.md", "moved\n")
		_, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
		want := fmt.Sprintf("bot PR #%d is open: check out %s at %s and re-run write, not %s", n, testBotBranch, f.fake.Ref(testKB, testBotBranch), f.base)
		if !errors.Is(err, ErrHeadMoved) || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want ErrHeadMoved with %q", err, want)
		}
		assertNoWrites(t, f)
	})
}

// The checkout is still checked against the commit it was made from.
func TestRunVerifiesTheCheckoutOnAMovedHead(t *testing.T) {
	f := newFixture(t)
	f.fake.SetFile(testKB, "main", "docs/new.md", "x")
	writeFile(t, f.dir, "docs/new.md", "x")
	_, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
	if err == nil || errors.Is(err, ErrHeadMoved) || !strings.Contains(err.Error(), "docs/new.md: not in the base commit") {
		t.Fatalf("err = %v", err)
	}
	assertNoWrites(t, f)
}

// The PR is merged after propose found it open: the commit lands on the
// branch of a merged PR, so the cursor stays and the next run, from the
// default branch, resets that branch.
func TestRunPRMergedBeforeEdit(t *testing.T) {
	f := newFixture(t)
	n := f.openBotPR(t)
	f.fake.SetHook(func(r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == fmt.Sprintf("/repos/acme/kb/pulls/%d", n) {
			f.mergeBotPR(n)
		}
	})
	_, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
	if !errors.Is(err, ErrHeadMoved) || !strings.Contains(err.Error(), fmt.Sprintf("bot PR #%d was merged or closed", n)) {
		t.Fatalf("err = %v, want ErrHeadMoved", err)
	}
	if c := f.cursor(); c != testFrom+"\n" {
		t.Fatalf("cursor = %q, want from", c)
	}
	if b := f.fake.PullRequests(testKB)[0].Body; b != "intro\n" {
		t.Fatalf("body = %q, want the one from before the run", b)
	}

	f.fake.SetHook(nil)
	f.base = f.fake.Ref(testKB, "main")
	res, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ActionOpened || res.PR.Number == n || !slices.Equal(f.fake.Parents(testKB, res.Commit), []string{f.base}) || f.cursor() != testTo+"\n" {
		t.Fatalf("next run: result = %+v, cursor = %q", res, f.cursor())
	}
}

// A PR closed without merging keeps no trace of the run: the controller
// records the ranges in its body as declined. Failing to restore the body
// does not hide why the run failed.
func TestRunPRClosedBeforeEdit(t *testing.T) {
	for name, restoreFails := range map[string]bool{"body restored": false, "restore fails": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			n := f.openBotPR(t)
			path, edits := fmt.Sprintf("/repos/acme/kb/pulls/%d", n), 0
			f.fake.SetHook(func(r *http.Request) {
				if r.Method != http.MethodPatch || r.URL.Path != path {
					return
				}
				edits++
				if edits == 1 {
					f.fake.SetPullState(testKB, n, "closed", "")
				} else if restoreFails {
					f.fake.FailStatus["PATCH "+path] = http.StatusBadGateway
				}
			})
			_, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
			if !errors.Is(err, ErrHeadMoved) || f.cursor() != testFrom+"\n" {
				t.Fatalf("err = %v, cursor = %q: want ErrHeadMoved and the cursor at from", err, f.cursor())
			}
			if b := f.fake.PullRequests(testKB)[0].Body; (b == "intro\n") == restoreFails {
				t.Fatalf("body = %q", b)
			}
		})
	}
}

func TestRunRefusedFastForward(t *testing.T) {
	const refPath = "/repos/acme/kb/git/refs/heads/" + testBotBranch
	run := func(t *testing.T, setup func(f *fixture)) error {
		f := newFixture(t)
		f.openBotPR(t)
		setup(f)
		_, err := Run(t.Context(), f.plan, f.rep, f.deps(t))
		if err == nil || f.cursor() != testFrom+"\n" {
			t.Fatalf("err = %v, cursor = %q: want an error and the cursor at from", err, f.cursor())
		}
		return err
	}
	t.Run("branch moved", func(t *testing.T) {
		err := run(t, func(f *fixture) {
			f.fake.SetHook(func(r *http.Request) {
				if r.Method == http.MethodPatch && r.URL.Path == refPath {
					f.fake.SetFile(testKB, testBotBranch, "docs/new.md", "x")
				}
			})
		})
		if !errors.Is(err, ErrHeadMoved) {
			t.Fatalf("err = %v, want ErrHeadMoved", err)
		}
	})
	t.Run("GitHub down", func(t *testing.T) {
		err := run(t, func(f *fixture) { f.fake.FailStatus["PATCH "+refPath] = http.StatusBadGateway })
		if errors.Is(err, ErrHeadMoved) {
			t.Fatalf("err = %v, want another error than ErrHeadMoved", err)
		}
	})
}

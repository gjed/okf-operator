package propose

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/reconcile"
	"github.com/gjed/okf-operator/internal/write"
)

const (
	regenB  = "---\ntype: concept\n---\n# B\n\nRebuilt.\n"
	handB   = "---\ntype: concept\n---\n# B\n\nEdited by hand on the branch.\n"
	strayMD = "notes/todo.md"
)

var tickedBox = strings.Replace(rebuildBox, "[ ]", "[x]", 1)

func tick(body string) string { return strings.Replace(body, rebuildBox, tickedBox, 1) }

func TestBoxInABody(t *testing.T) {
	sec := marker(testFrom, testTo)
	for name, tc := range map[string]struct {
		body   string
		ticked bool
	}{
		"empty":                      {"intro\n\n" + rebuildBox + "\n\n" + sec, false},
		"ticked":                     {"intro\n\n" + tickedBox + "\n\n" + sec, true},
		"ticked with a capital":      {"intro\n\n" + strings.Replace(rebuildBox, "[ ]", "[X]", 1) + "\n\n" + sec, true},
		"other text":                 {"- [x] <!-- okf:rebase -->Rebuild\n\n" + sec, true},
		"no marker":                  {"- [x] If you want to rebase/regenerate this PR, check this box\n\n" + sec, false},
		"in a section":               {"intro\n\n" + sec + tickedBox + "\n", false},
		"empty, ticked in a section": {"intro\n\n" + rebuildBox + "\n\n" + sec + tickedBox + "\n", false},
		"without a range marker":     {tickedBox + "\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			for _, body := range []string{tc.body, strings.ReplaceAll(tc.body, "\n", "\r\n")} {
				if got := RebuildRequested(body); got != tc.ticked {
					t.Errorf("RebuildRequested(%q) = %v", body, got)
				}
				if RebuildRequested(untick(body)) {
					t.Errorf("still ticked: %q", untick(body))
				}
			}
			// Only the box changes, and only outside the sections.
			_, before := split(tc.body)
			if _, after := split(untick(tc.body)); !slices.Equal(before, after) {
				t.Errorf("untick changed a section: %q", after)
			}
		})
	}
}

func TestBoxIsAddedOnce(t *testing.T) {
	sec := marker(testFrom, testTo)
	for body, want := range map[string]string{
		"intro\n\n" + sec: "intro\n\n" + rebuildBox + "\n\n" + sec,
		"intro\n":         "intro\n\n" + rebuildBox + "\n\n",
		sec:               rebuildBox + "\n\n" + sec,
	} {
		got := withBox(body)
		if got != want || withBox(got) != got || withBox(tick(got)) != tick(got) {
			t.Errorf("withBox(%q) = %q", body, got)
		}
	}
}

func TestBoxIsKeptWhenSectionsAreDropped(t *testing.T) {
	sec := marker(testFrom, testTo) + strings.Repeat("x", 20000) + "\n"
	body := "intro\n\n" + sec
	for range 6 {
		body = appendSection(withBox(body), sec)
		if n := len([]rune(body)); n > MaxBody {
			t.Fatalf("body has %d characters", n)
		}
	}
	if head, _ := split(body); strings.Count(body, boxTag) != 1 || !strings.Contains(head, rebuildBox) || !strings.Contains(head, "earlier ranges omitted") {
		t.Fatalf("head = %q", head)
	}
}

// The controller's PRs get the box, new ones and open ones without it. Those
// of the CLI do not, because nothing would read it.
func TestRunBox(t *testing.T) {
	for _, box := range []bool{true, false} {
		t.Run(strconv.FormatBool(box), func(t *testing.T) {
			f := newFixture(t)
			d := f.deps(t)
			d.RebuildBox = box
			if _, err := Run(t.Context(), f.plan, f.rep, d); err != nil {
				t.Fatal(err)
			}
			body := f.fake.PullRequests(testKB)[0].Body
			if head, _ := split(body); strings.Contains(head, rebuildBox) != box || strings.Contains(body, boxTag) != box {
				t.Errorf("new body = %q", body)
			}

			f = newFixture(t)
			pull := f.botPR(t, "intro\n\n"+marker(testMid, testFrom), nil)
			d = f.deps(t)
			d.RebuildBox, d.Base = box, pull.HeadSHA
			if _, err := Run(t.Context(), f.plan, f.rep, d); err != nil {
				t.Fatal(err)
			}
			body = f.fake.PullRequests(testKB)[0].Body
			if head, sections := split(body); strings.Contains(head, rebuildBox) != box || strings.Contains(body, boxTag) != box || len(sections) != 2 {
				t.Errorf("updated body = %q", body)
			}
		})
	}
}

// rewritten is what write did to one page of a rebuild.
type rewritten struct{ result, reason, content string }

// rewrite stands for write in a rebuild: it leaves the default branch checkout
// in f.dir with the given pages written.
func (c *conflictFixture) rewrite(t *testing.T, pages map[string]rewritten, left ...LeftPage) RegenerateFunc {
	t.Helper()
	return func(_ context.Context, changed []string, from, to string) (*Regenerated, error) {
		c.calls = append(c.calls, regenCall{changed, from, to})
		files := c.fake.Files(testKB, c.defHead)
		sub := &plan.Plan{Version: plan.Version, Source: testSource, Bundle: testBundle, From: from, To: to}
		rep := &write.Report{Version: write.Version, Source: testSource, Bundle: testBundle, From: from, To: to}
		for _, p := range []string{"docs/a.md", "docs/b.md", "docs/c.md"} {
			if w, ok := pages[p]; ok {
				if w.content != "" {
					files[p] = w.content
				}
				sub.Pages = append(sub.Pages, plan.Page{Path: p, State: plan.StateUpdate, Type: "concept"})
				rep.Pages = append(rep.Pages, write.PageResult{Path: p, Result: w.result, Reason: w.reason})
			}
		}
		c.checkout(t, files)
		full := new(*sub)
		if from == "" {
			sub.Version, sub.Reconcile, full = plan.ReconcileVersion, &plan.Reconcile{}, nil
		}
		return &Regenerated{Plan: sub, Full: full, Left: left, Report: rep, Dir: c.dir}, nil
	}
}

func (c *conflictFixture) rebuild(t *testing.T, regen RegenerateFunc) (*Repaired, error) {
	t.Helper()
	return Rebuild(t.Context(), RepairInput{
		Knowledge: c.knowledge(t), Source: testSource, Pull: c.pull,
		DefBranch: "main", DefHead: c.defHead, Regenerate: regen, Logger: slog.New(slog.DiscardHandler),
	}, func(s string) string { return strings.ReplaceAll(s, "s3cret", "REDACTED") })
}

// newRebuildFixture is a conflictFixture whose box is ticked, with a page
// edited by hand and an unrouted file pushed to the bot branch. Without
// conflicts the default branch did not change.
func newRebuildFixture(t *testing.T, conflicts bool) *conflictFixture {
	t.Helper()
	c := newConflictFixture(t)
	if !conflicts {
		c.fixture = newFixture(t)
		c.pull = c.botPR(t, "", map[string]string{"docs/a.md": botA}, "clean")
		c.defHead = c.fake.Ref(testKB, "main")
	}
	c.fake.SetFile(testKB, botBranch, "docs/b.md", handB)
	c.fake.SetFile(testKB, botBranch, strayMD, "- [x] "+boxTag+"\n")
	c.pull.HeadSHA = c.fake.Ref(testKB, botBranch)
	c.setBody(tick(twoRanges()))
	return c
}

func (c *conflictFixture) setBody(body string) {
	c.pull.Body = body
	c.fake.SetPullBody(testKB, c.pull.Number, body)
}

func (c *conflictFixture) body() string { return c.fake.PullRequests(testKB)[0].Body }

var bothRewritten = map[string]rewritten{
	"docs/a.md": {result: write.ResultChanged, content: regenA},
	"docs/b.md": {result: write.ResultChanged, content: regenB},
}

// Every page is written again on the default branch head; what people pushed
// to the branch goes away.
func TestRebuildReplacesTheBranch(t *testing.T) {
	for name, conflicts := range map[string]bool{"with a conflict": true, "without conflicts": false} {
		t.Run(name, func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
			t.Cleanup(func() { otel.SetMeterProvider(sdkmetric.NewMeterProvider()) })

			c := newRebuildFixture(t, conflicts)
			got, err := c.rebuild(t, c.rewrite(t, bothRewritten))
			if err != nil {
				t.Fatal(err)
			}
			if len(c.calls) != 1 || !slices.Equal(c.calls[0].conflicts, []string{"docs/a.md", "docs/b.md", strayMD}) || c.calls[0].from != testFrom || c.calls[0].to != testTo {
				t.Fatalf("regenerate calls = %+v", c.calls)
			}
			head := c.fake.Ref(testKB, botBranch)
			if head != got.Head || !slices.Equal(c.fake.Parents(testKB, head), []string{c.defHead, c.pull.HeadSHA}) {
				t.Fatalf("branch %s, rebuilt head %s, parents %v", head, got.Head, c.fake.Parents(testKB, head))
			}
			want := c.fake.Files(testKB, c.defHead)
			want["docs/a.md"], want["docs/b.md"] = regenA, regenB
			if files := c.fake.Files(testKB, head); !mapsEqual(files, want) {
				t.Fatalf("files = %v", files)
			}
			if got.Plan == nil || got.FromProvenance || len(got.Kept) != 0 {
				t.Errorf("rebuilt = %+v", got)
			}
			body := c.body()
			if !strings.HasPrefix(body, twoRanges()) || RebuildRequested(body) || !strings.Contains(body, "### Rebuild\n") ||
				!strings.Contains(body, "- changed: `docs/b.md`\n") || !strings.Contains(body, "- `"+strayMD+"`\n") {
				t.Errorf("body:\n%s", body)
			}
			if from, to, err := PRRange(body); err != nil || from != testFrom || to != testTo {
				t.Errorf("range after the rebuild = %s..%s, %v", from, to, err)
			}
			if msg := c.fake.Message(testKB, head); msg != "okf: rebuild okf/acme/api on main\n\nPages regenerated over 1111111..2222222: docs/a.md, docs/b.md\n" {
				t.Errorf("message = %q", msg)
			}
			if cur := c.cursor(); cur != testFrom+"\n" {
				t.Errorf("cursor = %q", cur)
			}
			if counts := repairCounts(t, reader); counts["okf.propose.repair=rebuild"] != 1 || len(counts) != 1 {
				t.Errorf("repairs = %v", counts)
			}
		})
	}
}

// A page that is not written keeps the PR's version, unless it conflicts or
// the PR never changed it.
func TestRebuildKeepsPagesItDoesNotWrite(t *testing.T) {
	over := func(p string) LeftPage { return LeftPage{Path: p, Reason: LeftOverLimit} }
	dropped := rewritten{result: write.ResultDropped, reason: write.ReasonValidationFailed}
	for name, tc := range map[string]struct {
		pages map[string]rewritten
		left  []LeftPage
		kept  []string
		want  map[string]string
		lines []string
	}{
		"over the page limit": {
			map[string]rewritten{"docs/a.md": bothRewritten["docs/a.md"]}, []LeftPage{over("docs/b.md")},
			[]string{"docs/b.md"}, map[string]string{"docs/a.md": regenA, "docs/b.md": handB},
			[]string{"- kept: `docs/b.md` (over the page limit; the PR's version was kept)\n"},
		},
		"dropped": {
			map[string]rewritten{"docs/a.md": bothRewritten["docs/a.md"], "docs/b.md": dropped}, nil,
			[]string{"docs/b.md"}, map[string]string{"docs/a.md": regenA, "docs/b.md": handB},
			[]string{"- dropped: `docs/b.md` (validation_failed; the PR's version was kept)\n"},
		},
		"conflicting": {
			map[string]rewritten{"docs/a.md": dropped, "docs/b.md": bothRewritten["docs/b.md"]}, nil,
			nil, map[string]string{"docs/a.md": humanA, "docs/b.md": regenB},
			[]string{"- dropped: `docs/a.md` (validation_failed; the main version was kept)\n"},
		},
		"not in the PR before": {
			bothRewritten, []LeftPage{over("docs/c.md")},
			nil, map[string]string{"docs/a.md": regenA, "docs/b.md": regenB},
			[]string{"- kept: `docs/c.md` (over the page limit, left to the next reconcile; the main version was kept)\n"},
		},
		"unchanged": {
			map[string]rewritten{"docs/a.md": bothRewritten["docs/a.md"], "docs/b.md": {result: write.ResultUnchanged}}, nil,
			nil, map[string]string{"docs/a.md": regenA, "docs/b.md": pageB},
			[]string{"- unchanged: `docs/b.md` (the main version was kept)\n"},
		},
		"ahead of the range": {
			map[string]rewritten{"docs/a.md": bothRewritten["docs/a.md"]}, []LeftPage{{Path: "docs/b.md", Reason: reconcile.SkipAhead}},
			nil, map[string]string{"docs/a.md": regenA, "docs/b.md": pageB},
			[]string{"- kept: `docs/b.md` (already ahead of `2222222`; the main version was kept)\n"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newRebuildFixture(t, true)
			got, err := c.rebuild(t, c.rewrite(t, tc.pages, tc.left...))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Kept, tc.kept) || (got.Plan == nil) != (len(tc.kept) > 0) {
				t.Errorf("rebuilt = %+v", got)
			}
			tc.want["docs/c.md"] = defC
			if files := c.fake.Files(testKB, got.Head); !mapsEqual(files, with(tc.want)) {
				t.Errorf("files = %v", files)
			}
			for _, line := range tc.lines {
				if !strings.Contains(c.body(), line) {
					t.Errorf("body lacks %q:\n%s", line, c.body())
				}
			}
		})
	}
}

// A rebuild that leaves the default branch's version of every page is still
// one commit, without a tree of no entries.
func TestRebuildWithNothingToCommit(t *testing.T) {
	c := newRebuildFixture(t, true)
	got, err := c.rebuild(t, c.rewrite(t, map[string]rewritten{"docs/a.md": {result: write.ResultUnchanged}}))
	if err != nil {
		t.Fatal(err)
	}
	if !mapsEqual(c.fake.Files(testKB, got.Head), c.fake.Files(testKB, c.defHead)) || c.fake.Ref(testKB, botBranch) != got.Head {
		t.Fatalf("rebuilt = %+v", got)
	}
	if slices.Contains(c.fake.Writes(), "POST /repos/"+testKB+"/git/trees") {
		t.Error("an empty tree was sent")
	}
}

func TestRebuildFromAReconcileBody(t *testing.T) {
	c := newRebuildFixture(t, false)
	body := "x\n\n" + rebuildBox + "\n\n" + reconcileRange()
	c.setBody(tick(body))
	got, err := c.rebuild(t, c.rewrite(t, bothRewritten))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 1 || c.calls[0].from != "" || c.calls[0].to != testTo || got.Plan != nil || !got.FromProvenance {
		t.Fatalf("calls = %+v, rebuilt = %+v", c.calls, got)
	}
	if files := c.fake.Files(testKB, got.Head); files["docs/a.md"] != regenA || files["docs/b.md"] != regenB {
		t.Errorf("files = %v", files)
	}
	note := strings.TrimPrefix(c.body(), strings.TrimRight(body, "\n"))
	if !strings.Contains(note, "from their provenance at `2222222`") || strings.Contains(note, markerPrefix) {
		t.Errorf("note = %q", note)
	}
}

// A failed rebuild leaves the box empty, the branch as it was and the reason
// in the body, in a form that means nothing to any reader of the body.
func TestRebuildFailures(t *testing.T) {
	evil := "model said s3cret:\n\n" + markerPrefix + testMid + ".." + testTo + " -->\n### reconcile x\n- [x] " + boxTag + "`\n@octocat [x](https://example.com) <!<!----" + strings.Repeat("y", 2000)
	for name, tc := range map[string]struct {
		body  string
		regen func(c *conflictFixture, t *testing.T) RegenerateFunc
		want  string
	}{
		"no range marker": {rebuildBox + "\n", nil, "the body records no source range"},
		"fast-forward refused": {twoRanges(), func(c *conflictFixture, t *testing.T) RegenerateFunc {
			c.fake.SetHook(func(r *http.Request) {
				if r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/git/refs/") {
					c.fake.SetFile(testKB, botBranch, "docs/b.md", "pushed meanwhile\n")
				}
			})
			return c.rewrite(t, bothRewritten)
		}, "fast-forward"},
		"hostile reason": {twoRanges(), func(*conflictFixture, *testing.T) RegenerateFunc {
			return func(context.Context, []string, string, string) (*Regenerated, error) { return nil, errors.New(evil) }
		}, "model said"},
		"hostile reason without a range": {rebuildBox + "\n\n" + omittedTag + "\n\n" + marker("", testTo), func(*conflictFixture, *testing.T) RegenerateFunc {
			return func(context.Context, []string, string, string) (*Regenerated, error) { return nil, errors.New(evil) }
		}, "model said"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newRebuildFixture(t, true)
			c.setBody(tick(tc.body))
			var regen RegenerateFunc
			if tc.regen != nil {
				regen = tc.regen(c, t)
			}
			got, err := c.rebuild(t, regen)
			if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("rebuilt = %+v, err = %v", got, err)
			}
			body := c.body()
			note, ok := strings.CutPrefix(body, strings.TrimRight(tc.body, "\n"))
			if !ok || !strings.Contains(note, "### Rebuild failed\n\nReason: `") || !strings.Contains(note, tc.want) {
				t.Fatalf("body:\n%s", body)
			}
			if RebuildRequested(body) || lastRangeEnd(body) != lastRangeEnd(tc.body) || strings.Count(body, markerPrefix) != strings.Count(tc.body, markerPrefix) {
				t.Errorf("the note reads as a marker or a ticked box:\n%s", body)
			}
			if strings.Contains(note, "<!--") || strings.Contains(note, "s3cret") || len(note) > maxFailureReason+200 {
				t.Errorf("note = %q", note)
			}
			// The reason is one code span on one line.
			_, reason, _ := strings.Cut(note, "Reason: ")
			line, _, _ := strings.Cut(reason, "\n")
			if strings.Count(line, "`") != 2 || !strings.HasPrefix(line, "`") || !strings.HasSuffix(line, "`") {
				t.Errorf("reason = %q", line)
			}
		})
	}
}

// Without the untick there is no rebuild: the next run would repeat it.
func TestRebuildStopsWhenTheBoxStaysTicked(t *testing.T) {
	patch := func(c *conflictFixture) string {
		return "PATCH /repos/" + testKB + "/pulls/" + strconv.Itoa(c.pull.Number)
	}
	t.Run("edit fails", func(t *testing.T) {
		c := newRebuildFixture(t, true)
		c.fake.FailStatus[patch(c)] = http.StatusBadGateway
		if _, err := c.rebuild(t, c.rewrite(t, bothRewritten)); err == nil || errors.Is(err, ErrHeadMoved) {
			t.Fatalf("err = %v", err)
		}
		if len(c.calls) != 0 || !RebuildRequested(c.body()) || !slices.Equal(c.fake.Writes(), []string{patch(c)}) {
			t.Fatalf("calls = %v, writes = %v", c.calls, c.fake.Writes())
		}
	})
	t.Run("PR closed", func(t *testing.T) {
		c := newRebuildFixture(t, true)
		c.fake.SetPullState(testKB, c.pull.Number, "closed", "")
		if _, err := c.rebuild(t, c.rewrite(t, bothRewritten)); !errors.Is(err, ErrHeadMoved) {
			t.Fatalf("err = %v, want ErrHeadMoved", err)
		}
		if len(c.calls) != 0 || !slices.Equal(c.fake.Writes(), []string{patch(c)}) {
			t.Fatalf("calls = %v, writes = %v", c.calls, c.fake.Writes())
		}
	})
}

// A note that cannot be written does not hide why the rebuild failed.
func TestRebuildReturnsTheFirstError(t *testing.T) {
	c := newRebuildFixture(t, true)
	_, err := c.rebuild(t, func(context.Context, []string, string, string) (*Regenerated, error) {
		c.fake.FailStatus["PATCH /repos/"+testKB+"/pulls/"+strconv.Itoa(c.pull.Number)] = http.StatusBadGateway
		return nil, errors.New("the model is down")
	})
	if err == nil || !strings.Contains(err.Error(), "the model is down") {
		t.Fatalf("err = %v", err)
	}
	if RebuildRequested(c.body()) {
		t.Error("the box is still ticked")
	}
}

// What people do to the body while the model writes survives the note, whether
// the rebuild succeeds or not.
func TestRebuildKeepsEditsMadeMeanwhile(t *testing.T) {
	for name, fail := range map[string]bool{"success": false, "failure": true} {
		t.Run(name, func(t *testing.T) {
			c := newRebuildFixture(t, true)
			regen := c.rewrite(t, bothRewritten)
			_, err := c.rebuild(t, func(ctx context.Context, changed []string, from, to string) (*Regenerated, error) {
				c.fake.SetPullBody(testKB, c.pull.Number, "Read this first.\n\n"+tick(twoRanges()))
				if fail {
					return nil, errors.New("the model is down")
				}
				return regen(ctx, changed, from, to)
			})
			if (err != nil) != fail {
				t.Fatal(err)
			}
			if body := c.body(); !strings.HasPrefix(body, "Read this first.\n\n") || !RebuildRequested(body) || !strings.Contains(body, "### Rebuild") {
				t.Errorf("body:\n%s", body)
			}
		})
	}
}

// A note never costs the body a range marker: its lists shrink to the room
// that is left, and without room for the shortest note the body stays.
func TestRebuildNoteKeepsTheRangeMarkers(t *testing.T) {
	one := "x\n\n" + rebuildBox + "\n\n" + marker(testFrom, testTo)
	for name, tc := range map[string]struct {
		body string
		room int
		fail bool
		note string // "" when the note does not fit
	}{
		"lists are cut":                 {twoRanges(), 1000, false, "### Rebuild\n"},
		"lists are cut, one section":    {one, 1000, false, "### Rebuild\n"},
		"no room":                       {twoRanges(), 50, false, ""},
		"no room, one section":          {one, 50, false, ""},
		"failure":                       {twoRanges(), 200, true, "### Rebuild failed\n"},
		"failure, no room":              {twoRanges(), 50, true, ""},
		"failure, no room, one section": {one, 50, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := newRebuildFixture(t, true)
			for i := range 60 {
				c.fake.SetFile(testKB, botBranch, "notes/"+strings.Repeat("n", 20)+strconv.Itoa(i)+".md", "pushed\n")
			}
			c.pull.HeadSHA = c.fake.Ref(testKB, botBranch)
			// Two characters each, so that bytes and characters differ.
			body := tc.body + strings.Repeat("é", MaxBody-tc.room-len(tc.body))
			c.setBody(tick(body))
			regen := c.rewrite(t, bothRewritten)
			if tc.fail {
				regen = func(context.Context, []string, string, string) (*Regenerated, error) {
					return nil, errors.New("the model is down")
				}
			}
			if _, err := c.rebuild(t, regen); (err != nil) != tc.fail {
				t.Fatal(err)
			}

			got := c.body()
			if n := len([]rune(got)); n > MaxBody {
				t.Errorf("body has %d characters", n)
			}
			if from, to, err := PRRange(got); err != nil || from != testFrom || to != testTo {
				t.Errorf("range after the note = %s..%s, %v", from, to, err)
			}
			note, ok := strings.CutPrefix(got, body)
			if !ok || (note == "") != (tc.note == "") || !strings.Contains(note, tc.note) {
				t.Fatalf("note = %q", note)
			}
			if tc.note != "" && !tc.fail && (!strings.Contains(note, "- changed: `docs/b.md`\n") || !strings.Contains(note, " more\n")) {
				t.Errorf("note = %q", note)
			}
		})
	}
}

func TestRebuildNoteIsBounded(t *testing.T) {
	changed := make([]string, 3000)
	for i := range changed {
		changed[i] = "`<!-- okf:range\n" + strconv.Itoa(i) + strings.Repeat("p", 50)
	}
	rep := &write.Report{}
	for i := range 100 {
		rep.Pages = append(rep.Pages, write.PageResult{Path: "docs/" + strconv.Itoa(i) + ".md", Result: write.ResultChanged})
	}
	for _, room := range []int{MaxBody, 4000, 1000, 400} {
		note := rebuildNote("main", testMid, testFrom, testTo, changed, nil, &Regenerated{Plan: &plan.Plan{}, Report: rep}, room)
		if len(note) > min(room, maxNoteListBytes+4000) || strings.Contains(note, "<!--") || !strings.Contains(note, " more\n") {
			t.Errorf("room %d: note of %d bytes: %.300q", room, len(note), note)
		}
	}
}

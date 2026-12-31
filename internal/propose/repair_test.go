package propose

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/reconcile"
	"github.com/gjed/okf-operator/internal/write"
)

const (
	humanA   = "---\ntype: concept\n---\n# A\n\nEdited by a human.\n"
	botA     = "---\ntype: concept\n---\n# A\n\nBot.\n"
	botB     = "---\ntype: concept\n---\n# B\n\nBot.\n"
	defC     = "---\ntype: concept\n---\n# C\n\nDefault.\n"
	regenA   = "---\ntype: concept\n---\n# A\n\nHuman text and bot range.\n"
	testMid  = commit1
	regenMsg = "okf: merge main into okf/acme/api\n"
)

func marker(from, to string) string {
	return markerPrefix + from + ".." + to + " -->\n### acme/api `" + short(from) + ".." + short(to) + "`\n\nPages:\n\n- changed: `docs/a.md`\n\n"
}

// twoRanges is the body of a bot PR that two runs updated.
func twoRanges() string {
	return "Knowledge updates.\n\n" + rebuildBox + "\n\n" + marker(testFrom, testMid) + marker(testMid, testTo)
}

type regenCall struct {
	conflicts []string
	from, to  string
}

// conflictFixture is a dirty bot PR: the bot branch changed docs/a.md and
// docs/b.md, the default branch changed docs/a.md and docs/c.md since.
type conflictFixture struct {
	*fixture
	pull    *Pull
	defHead string
	calls   []regenCall
}

func newConflictFixture(t *testing.T) *conflictFixture {
	t.Helper()
	f := newFixture(t)
	pull := f.botPR(t, twoRanges(), map[string]string{"docs/a.md": botA, "docs/b.md": botB}, "dirty")
	f.fake.SetFile(testKB, "main", "docs/a.md", humanA)
	f.fake.SetFile(testKB, "main", "docs/c.md", defC)
	return &conflictFixture{fixture: f, pull: pull, defHead: f.fake.Ref(testKB, "main")}
}

// regenerate stands for write: it leaves the default branch checkout in
// f.dir with docs/a.md replaced by content, unless content is empty.
func (c *conflictFixture) regenerate(t *testing.T, result, content string) RegenerateFunc {
	t.Helper()
	return func(_ context.Context, conflicts []string, from, to string) (*Regenerated, error) {
		c.calls = append(c.calls, regenCall{conflicts, from, to})
		files := c.fake.Files(testKB, c.defHead)
		if content != "" {
			files["docs/a.md"] = content
		}
		c.checkout(t, files)
		var pages []plan.Page
		var results []write.PageResult
		for _, p := range conflicts {
			pages = append(pages, plan.Page{Path: p, State: plan.StateUpdate, Type: "concept", SourcePaths: []string{"src/a.go"}})
			results = append(results, write.PageResult{Path: p, Result: result, Attempts: 1})
		}
		sub := &plan.Plan{Version: plan.Version, Source: testSource, Bundle: testBundle, From: from, To: to, Pages: pages}
		full := new(*sub)
		full.Pages = append([]plan.Page{{Path: "docs/b.md", State: plan.StateUpdate, Type: "concept"}}, pages...)
		if from == "" {
			sub.Version, sub.From, full = plan.ReconcileVersion, to, nil
			sub.Reconcile = &plan.Reconcile{}
			from = to
		}
		return &Regenerated{
			Plan: sub, Full: full, Dir: c.dir,
			Report: &write.Report{Version: write.Version, Source: testSource, Bundle: testBundle, From: from, To: to, Pages: results},
		}, nil
	}
}

func (c *conflictFixture) repair(t *testing.T, regen RegenerateFunc) (*Repaired, error) {
	t.Helper()
	return Repair(t.Context(), RepairInput{
		Knowledge: c.knowledge(t), Source: testSource, Pull: c.pull,
		DefBranch: "main", DefHead: c.defHead, Regenerate: regen, Logger: slog.New(slog.DiscardHandler),
	})
}

func TestRepairRegeneratesOnlyConflictingPages(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(sdkmetric.NewMeterProvider()) })

	c := newConflictFixture(t)
	got, err := c.repair(t, c.regenerate(t, write.ResultChanged, regenA))
	if err != nil {
		t.Fatal(err)
	}
	// Write ran for the one page both sides changed, over the whole range.
	if want := []regenCall{{[]string{"docs/a.md"}, testFrom, testTo}}; !slices.EqualFunc(c.calls, want, func(a, b regenCall) bool {
		return slices.Equal(a.conflicts, b.conflicts) && a.from == b.from && a.to == b.to
	}) {
		t.Fatalf("regenerate calls = %+v, want %+v", c.calls, want)
	}
	if !slices.Equal(got.Conflicts, []string{"docs/a.md"}) || got.Plan == nil {
		t.Fatalf("repaired = %+v", got)
	}
	// One commit on both parents, and the branch fast-forwarded to it.
	if head := c.fake.Ref(testKB, botBranch); head != got.Head || !slices.Equal(c.fake.Parents(testKB, head), []string{c.defHead, c.pull.HeadSHA}) {
		t.Fatalf("branch %s, repaired head %s, parents %v", head, got.Head, c.fake.Parents(testKB, got.Head))
	}
	want := with(map[string]string{"docs/a.md": regenA, "docs/b.md": botB, "docs/c.md": defC})
	if files := c.fake.Files(testKB, got.Head); !mapsEqual(files, want) {
		t.Fatalf("files = %v", files)
	}
	if msg := c.fake.Message(testKB, got.Head); !strings.HasPrefix(msg, regenMsg) || !strings.Contains(msg, "docs/a.md") {
		t.Errorf("message = %q", msg)
	}
	// The PR stays the same PR, keeps its sections and gains a note.
	pulls := c.fake.PullRequests(testKB)
	if len(pulls) != 1 || pulls[0].Number != c.pull.Number || !strings.HasPrefix(pulls[0].Body, twoRanges()) ||
		!strings.Contains(pulls[0].Body, "### Conflict repair") || !strings.Contains(pulls[0].Body, "- changed: `docs/a.md`\n") {
		t.Fatalf("pulls = %+v", pulls)
	}
	if _, _, err := PRRange(pulls[0].Body); err != nil {
		t.Errorf("the note broke the range markers: %v", err)
	}
	// The cursor is not touched, and nothing but the repair is counted.
	if cur := c.cursor(); cur != testFrom+"\n" {
		t.Fatalf("cursor = %q", cur)
	}
	for _, w := range c.fake.Writes() {
		if strings.Contains(w, "/contents/") {
			t.Errorf("repair wrote the cursor: %s", w)
		}
	}
	if counts := repairCounts(t, reader); counts["okf.propose.repair=regenerate"] != 1 || len(counts) != 1 {
		t.Fatalf("repairs = %v", counts)
	}
}

// A conflicting page the model leaves as it is, or that fails validation,
// keeps the default branch's version.
func TestRepairKeepsDefaultPageWhenWriteDoesNotChangeIt(t *testing.T) {
	for _, result := range []string{write.ResultUnchanged, write.ResultDropped} {
		t.Run(result, func(t *testing.T) {
			c := newConflictFixture(t)
			got, err := c.repair(t, c.regenerate(t, result, ""))
			if err != nil {
				t.Fatal(err)
			}
			files := c.fake.Files(testKB, got.Head)
			if files["docs/a.md"] != humanA || files["docs/b.md"] != botB || files["docs/c.md"] != defC {
				t.Fatalf("files = %v", files)
			}
			if body := c.fake.PullRequests(testKB)[0].Body; !strings.Contains(body, "- "+result+": `docs/a.md` (") ||
				!strings.Contains(body, "the main version was kept)") {
				t.Errorf("body lacks the kept page:\n%s", body)
			}
		})
	}
}

// A dirty PR with no page changed on both sides is merged as it is: no model,
// and no source range is needed.
func TestRepairWithoutConflictingPages(t *testing.T) {
	for name, body := range map[string]string{"usable range": twoRanges(), "no range": "just text"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			pull := f.botPR(t, body, map[string]string{"docs/b.md": botB}, "dirty")
			f.fake.SetFile(testKB, "main", "docs/c.md", defC)
			defHead := f.fake.Ref(testKB, "main")
			got, err := Repair(t.Context(), RepairInput{
				Knowledge: f.knowledge(t), Source: testSource, Pull: pull, DefBranch: "main", DefHead: defHead,
				Regenerate: func(context.Context, []string, string, string) (*Regenerated, error) {
					t.Fatal("regenerate called with no conflicting page")
					return nil, nil
				},
				Logger: slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Conflicts) != 0 || got.Plan != nil || got.FromProvenance || !slices.Equal(f.fake.Parents(testKB, got.Head), []string{defHead, pull.HeadSHA}) {
				t.Fatalf("repaired = %+v", got)
			}
			if files := f.fake.Files(testKB, got.Head); !mapsEqual(files, with(map[string]string{"docs/b.md": botB, "docs/c.md": defC})) {
				t.Fatalf("files = %v", files)
			}
		})
	}
}

func reconcileRange() string {
	return markerPrefix + testFrom + ".." + testTo + " -->\n### reconcile acme/api at `2222222`\n\nPages:\n"
}

// A PR whose range cannot be used is regenerated from provenance at the end of
// its last range.
func TestRepairFromProvenance(t *testing.T) {
	for name, body := range map[string]string{
		"omitted ranges":           rebuildBox + "\n\n" + omittedTag + " 2 earlier ranges omitted, see the commit history.\n\n" + marker(testMid, testTo),
		"reconcile section":        twoRanges() + reconcileRange(),
		"ranges that do not chain": "x\n\n" + rebuildBox + "\n\n" + marker(testFrom, testMid) + marker(testTo, testTo),
		"range without a start":    "x\n\n" + rebuildBox + "\n\n" + marker("", testTo),
	} {
		t.Run(name, func(t *testing.T) {
			c := newConflictFixture(t)
			c.pull.Body = body
			got, err := c.repair(t, c.regenerate(t, write.ResultRestamped, regenA))
			if err != nil {
				t.Fatal(err)
			}
			if len(c.calls) != 1 || c.calls[0].from != "" || c.calls[0].to != testTo {
				t.Fatalf("regenerate calls = %+v", c.calls)
			}
			if got.Plan != nil || !got.FromProvenance {
				t.Fatalf("repaired = %+v", got)
			}
			if files := c.fake.Files(testKB, got.Head); files["docs/a.md"] != regenA {
				t.Errorf("the restamped page was not committed: %q", files["docs/a.md"])
			}
			msg := c.fake.Message(testKB, got.Head)
			if !strings.Contains(msg, "from their provenance at "+short(testTo)) || strings.Contains(msg, "..") {
				t.Errorf("message = %q", msg)
			}
			after := c.fake.PullRequests(testKB)[0].Body
			note := strings.TrimPrefix(after, strings.TrimRight(body, "\n"))
			if !strings.Contains(note, "regenerated from their provenance at `"+short(testTo)+"`") ||
				!strings.Contains(note, "- restamped: `docs/a.md` (content unchanged, provenance refreshed)") || strings.Contains(note, markerPrefix) {
				t.Errorf("note = %q", note)
			}
			// The note does not change what a later repair reads.
			f1, t1, err1 := PRRange(body)
			f2, t2, err2 := PRRange(after)
			if f1 != f2 || t1 != t2 || (err1 == nil) != (err2 == nil) || lastRangeEnd(after) != testTo {
				t.Errorf("range after the repair = %s..%s %v, before %s..%s %v", f2, t2, err2, f1, t1, err1)
			}
		})
	}
}

// Pages left out keep the default branch's version and the note says why.
func TestRepairLeftOutPages(t *testing.T) {
	for reason, want := range map[string]string{
		reconcile.SkipCurrent:  "up to date at `" + short(testTo) + "`",
		reconcile.SkipUnrouted: "no routed source path at `" + short(testTo) + "`",
		reconcile.SkipAhead:    "already ahead of `" + short(testTo) + "`",
		LeftOverLimit:          "over the page limit, left to the next reconcile",
	} {
		t.Run(reason, func(t *testing.T) {
			c := newConflictFixture(t)
			c.pull.Body = twoRanges() + reconcileRange()
			regen := c.regenerate(t, write.ResultChanged, "")
			got, err := c.repair(t, func(ctx context.Context, conflicts []string, from, to string) (*Regenerated, error) {
				rg, err := regen(ctx, conflicts, from, to)
				rg.Plan.Pages, rg.Report.Pages = nil, nil
				rg.Left = []LeftPage{{Path: "docs/a.md", Reason: reason}}
				return rg, err
			})
			if err != nil {
				t.Fatal(err)
			}
			if files := c.fake.Files(testKB, got.Head); files["docs/a.md"] != humanA {
				t.Errorf("files = %v", files)
			}
			if body := c.fake.PullRequests(testKB)[0].Body; !strings.Contains(body, "- kept: `docs/a.md` ("+want+"; the main version was kept)") {
				t.Errorf("body:\n%s", body)
			}
			if msg := c.fake.Message(testKB, got.Head); msg != regenMsg {
				t.Errorf("message = %q", msg)
			}
		})
	}
}

func TestRepairMergesDeletions(t *testing.T) {
	f := newFixture(t)
	pull := f.botPR(t, twoRanges(), map[string]string{"docs/b.md": botB}, "dirty")
	f.fake.DeleteFile(testKB, botBranch, "docs/c.md")
	pull.HeadSHA = f.fake.Ref(testKB, botBranch)
	f.fake.SetFile(testKB, "main", "docs/a.md", humanA)
	got, err := Repair(t.Context(), RepairInput{
		Knowledge: f.knowledge(t), Source: testSource, Pull: pull, DefBranch: "main", DefHead: f.fake.Ref(testKB, "main"),
		Regenerate: nil, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := with(map[string]string{"docs/a.md": humanA, "docs/b.md": botB})
	delete(want, "docs/c.md")
	if files := f.fake.Files(testKB, got.Head); !mapsEqual(files, want) {
		t.Fatalf("files = %v", files)
	}
}

// A repair that cannot proceed writes nothing.
func TestRepairRefusals(t *testing.T) {
	tests := []struct {
		name, body, want string
		regen            func(c *conflictFixture, t *testing.T) RegenerateFunc
	}{
		{"no range", "just text", "no source range", nil},
		{"only an omitted note", omittedTag + " 2 earlier ranges omitted, see the commit history.\n", "no source range", nil},
		{"regeneration fails", twoRanges(), "no such commit", func(*conflictFixture, *testing.T) RegenerateFunc {
			return func(context.Context, []string, string, string) (*Regenerated, error) {
				return nil, errors.New("no such commit")
			}
		}},
		{"conflicting path that is not a page", twoRanges(), "the regeneration plan has pages [docs/zzz.md]", func(c *conflictFixture, t *testing.T) RegenerateFunc {
			return func(ctx context.Context, conflicts []string, from, to string) (*Regenerated, error) {
				rg, err := c.regenerate(t, write.ResultChanged, regenA)(ctx, conflicts, from, to)
				rg.Plan.Pages[0].Path = "docs/zzz.md"
				return rg, err
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newConflictFixture(t)
			c.pull.Body = tt.body
			var regen RegenerateFunc
			if tt.regen != nil {
				regen = tt.regen(c, t)
			}
			_, err := c.repair(t, regen)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "bot PR #") {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			assertNoWrites(t, c.fixture)
			if c.fake.Ref(testKB, botBranch) != c.pull.HeadSHA {
				t.Fatal("the bot branch moved")
			}
		})
	}
}

// A push to the bot branch after the repair read its head is not lost: the
// branch only fast-forwards.
func TestRepairFailsWhenBranchMoved(t *testing.T) {
	c := newConflictFixture(t)
	c.fake.SetHook(func(r *http.Request) {
		if r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/git/refs/") {
			c.fake.SetFile(testKB, botBranch, "docs/b.md", "pushed meanwhile\n")
		}
	})
	_, err := c.repair(t, c.regenerate(t, write.ResultChanged, regenA))
	if err == nil || !strings.Contains(err.Error(), "fast-forward") {
		t.Fatalf("err = %v", err)
	}
	if c.fake.Files(testKB, botBranch)["docs/b.md"] != "pushed meanwhile\n" {
		t.Fatal("the other push was lost")
	}
	if cur := c.cursor(); cur != testFrom+"\n" {
		t.Fatalf("cursor = %q", cur)
	}
}

func TestDiffTrees(t *testing.T) {
	e := func(sha string) Entry { return Entry{Mode: modeFile, SHA: sha} }
	base := map[string]Entry{"a": e("1"), "b": e("1"), "c": e("1"), "d": e("1"), "e": e("1"), "f": e("1")}
	def := map[string]Entry{"a": e("2"), "b": e("1"), "c": e("3"), "d": e("2"), "e": e("1"), "f": e("2"), "g": e("1")}
	head := map[string]Entry{"a": e("4"), "b": e("2"), "c": e("3"), "d": e("1"), "f": e("2"), "h": e("5")}
	// a: both sides changed it, differently. b: the bot only. c, f: both made
	// the same change. d: the default branch only. e: the bot deleted it.
	// g, h: added on one side.
	conflicts, take := diffTrees(base, def, head)
	if !slices.Equal(conflicts, []string{"a"}) {
		t.Errorf("conflicts = %v, want [a]", conflicts)
	}
	got := map[string]string{}
	for p, en := range take {
		if en == nil {
			got[p] = "delete"
		} else {
			got[p] = en.SHA
		}
	}
	if want := (map[string]string{"b": "2", "e": "delete", "h": "5"}); !maps.Equal(got, want) {
		t.Errorf("take = %v, want %v", got, want)
	}
}

func TestDiffTreesDeleteAgainstModify(t *testing.T) {
	e := func(sha string) Entry { return Entry{Mode: modeFile, SHA: sha} }
	base := map[string]Entry{"a": e("1"), "b": e("1")}
	def := map[string]Entry{"b": e("1")}  // default deleted a
	head := map[string]Entry{"a": e("2")} // bot modified a and deleted b
	conflicts, take := diffTrees(base, def, head)
	if en, ok := take["b"]; !slices.Equal(conflicts, []string{"a"}) || len(take) != 1 || !ok || en != nil {
		t.Fatalf("conflicts = %v, take = %v", conflicts, take)
	}
}

func TestPRRange(t *testing.T) {
	from, to, err := PRRange(twoRanges())
	if err != nil || from != testFrom || to != testTo {
		t.Fatalf("range = %s..%s, %v", from, to, err)
	}
	if from, to, err = PRRange("x\n\n" + marker(testMid, testTo)); err != nil || from != testMid || to != testTo {
		t.Fatalf("single range = %s..%s, %v", from, to, err)
	}
}

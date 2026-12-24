package write

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/provenance"
)

// withRouted is alphaPage stamped by an earlier run at testCursor with the
// routed set routed.
func withRouted(t *testing.T, routed ...string) string {
	t.Helper()
	return stamped(t, alphaPage, provenance.Fields{
		SourceRepo: testSource, SourceSHA: testCursor, SourcePaths: []string{"src/a.go"},
		UpdatedAt: testNow, GeneratedBy: "okf-operator/0.9.0/old", RoutedPaths: routed,
	})
}

// write stamps routed_paths from the reconcile entry, carries a known set
// forward, keeps an unknown set unknown, and never keeps a model's value.
func TestRunStampsRoutedPaths(t *testing.T) {
	modelRouted := strings.Replace(alphaNew, "title: Alpha\n", "title: Alpha\nrouted_paths: [src/fake.go]\n", 1)
	cases := map[string]struct {
		current string
		reply   string
		plan    func(t *testing.T) *plan.Plan
		want    []string
	}{
		"reconcile entry overwrites the model's value": {
			current: withRouted(t, "src/a.go"),
			reply:   modelRouted,
			plan: func(*testing.T) *plan.Plan {
				entry := hunksEntry(alphaPath, testCursor)
				entry.RoutedPaths = []string{"src/a.go", "src/b.go", "src/c.go"}
				return reconcilePlan(testPlan(updatePage(alphaPath, "src/a.go", "src/b.go")), entry)
			},
			want: []string{"src/a.go", "src/b.go", "src/c.go"},
		},
		"version 1 carries the set forward, the reply dropping the key": {
			current: withRouted(t, "src/a.go", "src/gone.go", "src/old.go", "src/z.go"),
			reply:   alphaNew,
			plan: func(*testing.T) *plan.Plan {
				p := testPlan(updatePage(alphaPath, "src/a.go", "src/b.go"))
				p.ChangedPaths = []plan.ChangedPath{
					{Path: "src/a.go", Status: "modified"},
					{Path: "src/b.go", Status: "added"},
					{Path: "src/gone.go", Status: "removed"},
					{Path: "src/new.go", Status: "renamed", PreviousPath: "src/old.go"},
				}
				return p
			},
			want: []string{"src/a.go", "src/b.go", "src/z.go"},
		},
		"reconcile entry without routed paths carries the set forward": {
			current: withRouted(t, "src/z.go"),
			reply:   alphaNew,
			plan: func(*testing.T) *plan.Plan {
				return reconcilePlan(testPlan(updatePage(alphaPath, "src/a.go")), hunksEntry(alphaPath, testCursor))
			},
			want: []string{"src/a.go", "src/z.go"},
		},
		"unknown set stays unknown and the model's value is removed": {
			current: alphaPage,
			reply:   modelRouted,
			plan: func(*testing.T) *plan.Plan {
				return testPlan(updatePage(alphaPath, "src/a.go"))
			},
			want: nil,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			writeFile(t, e.kb, alphaPath, tc.current)
			e.llm.push(respond(tc.reply))
			rep, err := e.run(tc.plan(t))
			if err != nil {
				t.Fatal(err)
			}
			if rep.Pages[0].Result != ResultChanged {
				t.Fatalf("page = %+v, want changed", rep.Pages[0])
			}
			got := readFile(t, filepath.Join(e.kb, alphaPath))
			f, _, err := provenance.Parse([]byte(got))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f.RoutedPaths, tc.want) {
				t.Errorf("routed_paths = %#v, want %#v\n%s", f.RoutedPaths, tc.want, got)
			}
			if tc.want == nil && strings.Contains(got, provenance.KeyRoutedPaths) {
				t.Errorf("page keeps routed_paths:\n%s", got)
			}
		})
	}
}

// A reply equal to the current page apart from routed_paths is unchanged.
func TestRunRoutedPathsOnlyIsUnchanged(t *testing.T) {
	e := newEnv(t)
	current := withRouted(t, "src/a.go")
	writeFile(t, e.kb, alphaPath, current)
	snap := tree(t, e.kb)
	reply := strings.Replace(current, "routed_paths:\n  - src/a.go\n", "routed_paths:\n  - src/fake.go\n", 1)
	if reply == current {
		t.Fatalf("fixture has no routed_paths:\n%s", current)
	}
	e.llm.push(respond(reply))
	rep, err := e.run(testPlan(updatePage(alphaPath, "src/a.go")))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pages[0].Result != ResultUnchanged {
		t.Errorf("page = %+v, want unchanged", rep.Pages[0])
	}
	requireSameTree(t, snap, tree(t, e.kb))
}

// countingSource records the base of every compare call.
type countingSource struct {
	Source
	bases []string
}

func (c *countingSource) Changes(ctx context.Context, repo, base, head string) ([]plan.ChangedPath, error) {
	c.bases = append(c.bases, base)
	return c.Source.Changes(ctx, repo, base, head)
}

// What changed between a page's source_sha and the plan's from was never shown
// to the model, so those files leave routed_paths.
func TestRunRoutedPathsAfterSkippedRange(t *testing.T) {
	const older = "4444444444444444444444444444444444444444"
	many := make([]map[string]any, plan.MaxCompareFiles)
	for i := range many {
		many[i] = patched(fmt.Sprintf("f%d.go", i), srcPatchA)
	}
	cases := map[string]struct {
		status  string
		files   []map[string]any
		changed []plan.ChangedPath // the plan's range
		want    []string
	}{
		"skipped files are left out": {
			status: "ahead",
			files:  []map[string]any{patched("src/a.go", srcPatchA), {"filename": "src/n.go", "status": "renamed", "previous_filename": "src/c.go"}},
			want:   []string{"src/b.go"},
		},
		"a skipped file stays out after a hunk": {
			status:  "ahead",
			files:   []map[string]any{patched("src/a.go", srcPatchA)},
			changed: []plan.ChangedPath{{Path: "src/a.go", Status: "modified"}},
			want:    []string{"src/b.go", "src/c.go"},
		},
		"a skipped file added again is shown whole": {
			status:  "ahead",
			files:   []map[string]any{{"filename": "src/a.go", "status": "removed"}},
			changed: []plan.ChangedPath{{Path: "src/a.go", Status: "added"}},
			want:    []string{"src/a.go", "src/b.go", "src/c.go"},
		},
		"diverged leaves every file out": {status: "diverged", want: []string{}},
		"300 files leave every file out": {status: "ahead", files: many, want: []string{}},
		"a page ahead of from skipped nothing": {
			status: "behind",
			want:   []string{"src/a.go", "src/b.go", "src/c.go"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			for _, pg := range []string{alphaPath, betaPath} {
				writeFile(t, e.kb, pg, stamped(t, alphaPage, provenance.Fields{
					SourceRepo: testSource, SourceSHA: older, SourcePaths: []string{"src/a.go"},
					UpdatedAt: testNow, GeneratedBy: "okf-operator/0.9.0/old",
					RoutedPaths: []string{"src/a.go", "src/b.go", "src/c.go"},
				}))
			}
			files := tc.files
			if files == nil {
				files = []map[string]any{}
			}
			body, err := json.Marshal(map[string]any{"status": tc.status, "files": files})
			if err != nil {
				t.Fatal(err)
			}
			e.gh.SetCompare(testSource, older, testCursor, body)
			e.llm.push(respond(alphaNew), respond(alphaNew))
			p := testPlan(updatePage(alphaPath, "src/b.go"), updatePage(betaPath, "src/b.go"))
			if tc.changed != nil {
				p = testPlan(updatePage(alphaPath, "src/a.go", "src/b.go"), updatePage(betaPath, "src/a.go", "src/b.go"))
				p.ChangedPaths = tc.changed
			}
			src := &countingSource{}
			if _, err := e.run(p, func(d *Deps) { src.Source, d.Source = d.Source, src }); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(src.bases, []string{older}) {
				t.Errorf("compare bases = %v, want one call for %s", src.bases, older)
			}
			for _, pg := range []string{alphaPath, betaPath} {
				f, _, err := provenance.Parse([]byte(readFile(t, filepath.Join(e.kb, pg))))
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(f.RoutedPaths, tc.want) {
					t.Errorf("%s routed_paths = %#v, want %#v", pg, f.RoutedPaths, tc.want)
				}
			}
		})
	}
}

// A page at the plan's from, or without a routed set, needs no compare call, and
// a compare that fails stops the run before a model call.
func TestRunRoutedPathsCompareCalls(t *testing.T) {
	e := newEnv(t)
	writeFile(t, e.kb, alphaPath, withRouted(t, "src/a.go"))
	e.llm.push(respond(alphaNew), respond(betaNew))
	src := &countingSource{}
	count := func(d *Deps) { src.Source, d.Source = d.Source, src }
	if _, err := e.run(testPlan(updatePage(alphaPath, "src/a.go"), updatePage(betaPath, "src/b.go")), count); err != nil {
		t.Fatal(err)
	}
	if len(src.bases) != 0 {
		t.Errorf("compare bases = %v, want none", src.bases)
	}

	e = newEnv(t)
	writeFile(t, e.kb, alphaPath, stamped(t, alphaPage, provenance.Fields{
		SourceRepo: testSource, SourceSHA: testCommit, SourcePaths: []string{"src/a.go"},
		UpdatedAt: testNow, GeneratedBy: "okf-operator/0.9.0/old", RoutedPaths: []string{"src/a.go"},
	}))
	e.gh.SetCompare(testSource, testCommit, testCursor, []byte(`{"status":"sideways"}`))
	if _, err := e.run(testPlan(updatePage(alphaPath, "src/a.go"))); err == nil {
		t.Error("run succeeded, want the compare error")
	}
	e.requireNoModelCall()
}

// routed_paths is kept out of the prompt and the budget, so a broad route does
// not push its page over --max-tokens-per-page; Stamp writes it back.
func TestRunRoutedPathsKeptOutOfPrompt(t *testing.T) {
	routed := []string{"src/a.go"}
	for i := range 2000 {
		routed = append(routed, fmt.Sprintf("src/gen/file%04d.go", i))
	}
	e := newEnv(t)
	writeFile(t, e.kb, alphaPath, withRouted(t, routed...))
	e.llm.push(respond(alphaNew))
	rep, err := e.run(testPlan(updatePage(alphaPath, "src/a.go")))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pages[0].Result != ResultChanged {
		t.Fatalf("page = %+v, want changed", rep.Pages[0])
	}
	if user := e.llm.requests()[0].User; strings.Contains(user, provenance.KeyRoutedPaths) {
		t.Errorf("prompt holds routed_paths")
	}
	f, _, err := provenance.Parse([]byte(readFile(t, filepath.Join(e.kb, alphaPath))))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.RoutedPaths) != len(routed) {
		t.Errorf("routed_paths has %d paths, want %d", len(f.RoutedPaths), len(routed))
	}
}

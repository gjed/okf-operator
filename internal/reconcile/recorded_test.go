package reconcile

import (
	"reflect"
	"testing"

	"github.com/gjed/okf-operator/internal/plan"
)

// A page no route names any more is a deletion candidate only when every path
// in its source_paths and routed_paths is gone.
func TestDeletionCandidatesUseAllRecordedPaths(t *testing.T) {
	for name, tc := range map[string]struct {
		page string
		want []string // the candidate's paths, nil when the page is none
	}{
		"a path only routed_paths holds remains": {
			page: recorded(baseB, []string{"src/a.go", "src/b.go"}, "src/a.go"),
		},
		"a path only source_paths holds remains": {
			page: recorded(baseB, []string{"src/a.go"}, "src/b.go"),
		},
		"all recorded paths are gone": {
			page: recorded(baseB, []string{"src/a.go", "src/c.go"}, "src/a.go", "src/d.go"),
			want: []string{"src/a.go", "src/c.go", "src/d.go"},
		},
		"no routed_paths, source path remains": {
			page: generated(testSource, baseB, "src/b.go"),
		},
		"no routed_paths, source paths are gone": {
			page: generated(testSource, baseB, "src/a.go"),
			want: []string{"src/a.go"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, widenedRouting, "src/b.go")
			f.cursor(f.head)
			f.page("product/old.md", tc.page)
			p, err := f.build(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			want := []plan.DeletionCandidate{}
			if tc.want != nil {
				want = append(want, plan.DeletionCandidate{Path: "product/old.md", SourceSHA: baseB, SourcePaths: tc.want})
			}
			if !reflect.DeepEqual(p.Reconcile.DeletionCandidates, want) {
				t.Errorf("candidates = %+v, want %+v", p.Reconcile.DeletionCandidates, want)
			}
		})
	}
}

// Renaming any path in source_paths or routed_paths gives the reason rename.
func TestRenameUsesAllRecordedPaths(t *testing.T) {
	renamed := []string{"src/b.go", "src/c.go"}
	for name, tc := range map[string]struct {
		page    string
		from    string
		to      string
		sources []string
		entry   plan.ReconcilePage
	}{
		"only routed_paths holds the path": {
			page: recorded(baseB, []string{"src/a.go", "src/b.go"}, "src/a.go"),
			from: "src/b.go", to: "src/c.go", sources: renamed,
			entry: plan.ReconcilePage{Reason: plan.ReasonRename, Evidence: plan.EvidenceHunks, Base: baseB, RoutedPaths: []string{"src/a.go", "src/c.go"}},
		},
		// The page missed an earlier change to src/b.go, so src/c.go waits.
		"only source_paths holds the path": {
			page: recorded(baseB, []string{"src/a.go"}, "src/b.go"),
			from: "src/b.go", to: "src/c.go", sources: renamed,
			entry: plan.ReconcilePage{Reason: plan.ReasonRename, Evidence: plan.EvidenceHunks, Base: baseB, RoutedPaths: []string{"src/a.go"}},
		},
		"no routed_paths, source path renamed": {
			page: generated(testSource, baseB, "src/b.go"),
			from: "src/b.go", to: "src/c.go", sources: renamed,
			entry: plan.ReconcilePage{Reason: plan.ReasonRename, Evidence: plan.EvidenceHunks, Base: baseB, RoutedPaths: []string{"src/a.go", "src/c.go"}},
		},
		"no routed_paths, another path renamed": {
			page: generated(testSource, baseB, "src/a.go"),
			from: "src/b.go", to: "src/c.go", sources: renamed,
			entry: plan.ReconcilePage{Reason: plan.ReasonStale, Evidence: plan.EvidenceHunks, Base: baseB, RoutedPaths: []string{"src/a.go", "src/c.go"}},
		},
		"widened takes precedence": {
			page: recorded(baseB, []string{"lib/old.go", "src/a.go"}, "src/a.go"),
			from: "lib/old.go", to: "lib/new.go", sources: []string{"src/c.go"},
			entry: plan.ReconcilePage{Reason: plan.ReasonWidened, Evidence: plan.EvidenceFiles, RoutedPaths: []string{"src/a.go", "src/c.go"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, widenedRouting, "src/a.go", "src/c.go")
			f.cursor(f.head)
			f.page("product/w.md", tc.page)
			f.compare(baseB, "ahead", map[string]any{"filename": tc.to, "status": "renamed", "previous_filename": tc.from})
			p, err := f.build(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			tc.entry.Path = "product/w.md"
			if want := []plan.ReconcilePage{tc.entry}; !reflect.DeepEqual(p.Reconcile.Pages, want) {
				t.Errorf("entries = %+v, want %+v", p.Reconcile.Pages, want)
			}
			if want := []plan.Page{{Path: "product/w.md", State: plan.StateUpdate, SourcePaths: tc.sources}}; !reflect.DeepEqual(p.Pages, want) {
				t.Errorf("pages = %+v, want %+v", p.Pages, want)
			}
		})
	}
}

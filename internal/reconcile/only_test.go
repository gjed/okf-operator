package reconcile

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/gjed/okf-operator/internal/plan"
)

const onlyRouting = `version: 1
sources:
  - repo: acme/api
    bundle: product
    routes:
      - page: product/a.md
        paths: ["src/**"]
      - page: product/ahead.md
        paths: ["src/**"]
      - page: product/current.md
        paths: ["src/**"]
      - page: product/gone.md
        paths: ["gone/**"]
`

// onlyFixture has a stale page, one ahead of the head, a current one and one
// without a routed path.
func onlyFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, onlyRouting, "src/a.go")
	f.cursor(f.head)
	f.page("product/a.md", generated(testSource, baseB, "src/a.go"))
	f.page("product/ahead.md", generated(testSource, baseC, "src/a.go"))
	f.page("product/current.md", generated(testSource, f.head, "src/a.go"))
	f.page("product/gone.md", generated(testSource, baseD, "gone/a.go"))
	f.compare(baseB, "ahead", modified("src/a.go"))
	f.compare(baseC, "behind")
	return f
}

func only(skipped map[string]string, pages ...string) func(*Deps) {
	return func(d *Deps) {
		d.Only = pages
		d.Skipped = func(page, reason string) { skipped[page] = reason }
	}
}

func pagePaths(p *plan.Plan) []string {
	var out []string
	for _, pg := range p.Pages {
		out = append(out, pg.Path)
	}
	return out
}

// A restricted plan neither fails on nor compares for another page.
func TestOnlyLeavesOtherPagesAlone(t *testing.T) {
	f := onlyFixture(t)
	// A malformed route target outside the restriction does not fail it.
	f.page("product/current.md", "---\ntype: [\n---\n")
	skipped := map[string]string{}
	p, err := f.build(t.Context(), only(skipped, "product/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if got := pagePaths(p); !slices.Equal(got, []string{"product/a.md"}) || len(skipped) != 0 {
		t.Fatalf("pages = %v, skipped = %v", got, skipped)
	}
	for _, req := range f.fake.Requests() {
		if strings.Contains(req, "/compare/"+baseC) {
			t.Errorf("compared for a page outside the restriction: %s", req)
		}
	}
}

func TestOnlyReportsSkippedPages(t *testing.T) {
	f := onlyFixture(t)
	skipped := map[string]string{}
	p, err := f.build(t.Context(), only(skipped, "product/ahead.md", "product/current.md", "product/gone.md", "product/index.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"product/ahead.md": SkipAhead, "product/current.md": SkipCurrent, "product/gone.md": SkipUnrouted}
	if len(p.Pages) != 0 || len(p.Reconcile.DeletionCandidates) != 0 || !maps.Equal(skipped, want) {
		t.Fatalf("pages = %v, candidates = %v, skipped = %v", p.Pages, p.Reconcile.DeletionCandidates, skipped)
	}
}

// Rewrite plans a current page from its whole files. It leaves out the same
// other pages as before, and does nothing without Only.
func TestOnlyRewritesCurrentPages(t *testing.T) {
	f := onlyFixture(t)
	skipped := map[string]string{}
	rewrite := func(d *Deps) { d.Rewrite = true }
	p, err := f.build(t.Context(), only(skipped, "product/ahead.md", "product/current.md", "product/gone.md"), rewrite)
	if err != nil {
		t.Fatal(err)
	}
	if got := pagePaths(p); !slices.Equal(got, []string{"product/current.md"}) || p.Pages[0].State != plan.StateUpdate || !slices.Equal(p.Pages[0].SourcePaths, []string{"src/a.go"}) {
		t.Fatalf("pages = %+v", p.Pages)
	}
	if rp := p.Reconcile.Pages[0]; rp.Evidence != plan.EvidenceFiles || rp.Base != "" || !slices.Equal(rp.RoutedPaths, []string{"src/a.go"}) {
		t.Errorf("reconcile page = %+v", rp)
	}
	if want := map[string]string{"product/ahead.md": SkipAhead, "product/gone.md": SkipUnrouted}; !maps.Equal(skipped, want) {
		t.Errorf("skipped = %v", skipped)
	}

	f.page("product/ahead.md", generated(testSource, f.head, "src/a.go"))
	if p, err = f.build(t.Context(), rewrite); err != nil {
		t.Fatal(err)
	}
	if got := pagePaths(p); !slices.Equal(got, []string{"product/a.md"}) {
		t.Errorf("without Only: pages = %v", got)
	}
}

func TestWithoutOnlyAnAheadPageStillFails(t *testing.T) {
	if _, err := onlyFixture(t).build(t.Context()); !errors.Is(err, ErrRollback) {
		t.Fatalf("err = %v, want ErrRollback", err)
	}
}

func TestOnlyIsNotCounted(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	prev := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(prev) })

	f := onlyFixture(t)
	if _, err := f.build(t.Context(), only(map[string]string{}, "product/a.md")); err != nil {
		t.Fatal(err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if strings.HasPrefix(m.Name, "okf.reconcile.") {
				t.Errorf("a restricted plan added to %s", m.Name)
			}
		}
	}
}

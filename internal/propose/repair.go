package propose

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/reconcile"
	"github.com/gjed/okf-operator/internal/write"
)

// Regenerated is what a RegenerateFunc wrote: the plan it ran write for
// (conflicting pages only), the conflicting pages it left out of that plan,
// the write report and the checkout of the default branch head that write
// changed. Full is the plan of the whole range, nil when the pages were
// regenerated from their provenance.
type Regenerated struct {
	Plan   *plan.Plan
	Full   *plan.Plan
	Left   []LeftPage
	Report *write.Report
	Dir    string
}

// LeftPage is a conflicting page that was not given to write, so it keeps the
// default branch's version. Reason is a reconcile.Skip reason or
// LeftOverLimit.
type LeftPage struct {
	Path, Reason string
}

// LeftOverLimit is the reason of a page over the page limit of a repair.
const LeftOverLimit = "over_page_limit"

// RegenerateFunc runs write for the conflicting pages in a checkout of the
// default branch head, so the page the model updates is the default branch's
// version. It plans them over the source range from..to, or from their
// provenance at to when from is empty (the PR's range cannot be used) or the
// range cannot be planned.
type RegenerateFunc func(ctx context.Context, conflicts []string, from, to string) (*Regenerated, error)

// Repairer is what Repair needs of the knowledge repo.
type Repairer interface {
	Tree(ctx context.Context, commit string) (map[string]Entry, error)
	MergeBase(ctx context.Context, a, b string) (string, error)
	CommitMerge(ctx context.Context, parents []string, reuse map[string]*Entry, files map[string]File, message string) (string, error)
	MoveBranch(ctx context.Context, branch, sha string, fastForward bool) error
	EditPR(ctx context.Context, number int, body string) (*Pull, error)
}

// RepairInput is what Repair works on: the open bot PR as the run read it
// (Pull.HeadSHA is the head H) and the default branch head D.
type RepairInput struct {
	Knowledge          Repairer
	Source             string
	Pull               *Pull
	DefBranch, DefHead string
	Regenerate         RegenerateFunc
	Logger             *slog.Logger
}

// Repaired is the outcome of Repair.
type Repaired struct {
	// Head is the new head of the bot branch: a commit whose parents are the
	// default branch head and the old PR head.
	Head string
	// Conflicts are the pages both branches changed, regenerated or not.
	Conflicts []string
	// Plan is the plan of the PR's whole range, nil when no page conflicted
	// or the pages were regenerated from their provenance.
	Plan *plan.Plan
	// FromProvenance is true when the pages were regenerated from their
	// provenance, so no plan describes the new head.
	FromProvenance bool
}

// Repair brings a conflicting bot PR back to a branch that merges. It finds
// the pages both the bot branch and the default branch changed since their
// merge base from the git trees, regenerates only those with in.Regenerate
// over the PR's whole source range, or from their own provenance at the end of
// its last range when that range cannot be used, and pushes one commit with parents D and
// H, so the PR keeps its number and history. Bot changes to other pages and
// default branch changes to other pages are kept as they are. A conflicting
// page that is left out or that write does not regenerate keeps the default
// branch's version.
//
// It reads no cursor and writes none. Everything it can refuse (a PR body
// without a range marker, the plan's pages) is checked before the first write, and the
// branch only moves as a fast-forward of H, so a push that landed meanwhile
// fails the repair. When only the PR body edit fails, after that push, Repair
// returns the Repaired value along with the error.
func Repair(ctx context.Context, in RepairInput) (*Repaired, error) {
	pull := in.Pull
	mergeBase, err := in.Knowledge.MergeBase(ctx, in.DefHead, pull.HeadSHA)
	if err != nil {
		return nil, err
	}
	baseTree, defTree, headTree, err := trees(ctx, in.Knowledge, mergeBase, in.DefHead, pull.HeadSHA)
	if err != nil {
		return nil, err
	}
	conflicts, take := diffTrees(baseTree, defTree, headTree)
	out := &Repaired{Conflicts: conflicts}

	files := map[string]File{}
	var rg *Regenerated
	var from, to string
	if len(conflicts) > 0 {
		var rangeErr error
		if from, to, rangeErr = PRRange(pull.Body); rangeErr != nil {
			if to = lastRangeEnd(pull.Body); to == "" {
				return nil, fmt.Errorf("bot PR #%d cannot be regenerated: the body records no source range", pull.Number)
			}
			in.Logger.InfoContext(ctx, "bot PR range cannot be used: regenerating from provenance",
				"source", in.Source, "pr", pull.Number, "to", to, "reason", rangeErr.Error())
		}
		if rg, err = in.Regenerate(ctx, conflicts, from, to); err != nil {
			return nil, fmt.Errorf("bot PR #%d: %w", pull.Number, err)
		}
		if files, err = regeneratedFiles(rg, conflicts, defTree); err != nil {
			return nil, fmt.Errorf("bot PR #%d: %w", pull.Number, err)
		}
		out.Plan, out.FromProvenance = rg.Full, rg.Full == nil
		if out.FromProvenance {
			from = ""
		}
	}

	msg := repairMessage(in.DefBranch, Branch(in.Source), from, to, rg)
	if out.Head, err = in.Knowledge.CommitMerge(ctx, []string{in.DefHead, pull.HeadSHA}, take, files, msg); err != nil {
		return nil, err
	}
	if err := in.Knowledge.MoveBranch(ctx, Branch(in.Source), out.Head, true); err != nil {
		return nil, err
	}
	repaired(ctx, in.Source, RepairRegenerate)
	trace.SpanFromContext(ctx).SetAttributes(attribute.Int("okf.propose.repair.conflicts", len(conflicts)))
	in.Logger.InfoContext(ctx, "bot PR repaired: default branch merged in", "source", in.Source, "pr", pull.Number,
		"commit", out.Head, "conflicts", len(conflicts), "regenerated", len(files))
	if _, err := in.Knowledge.EditPR(ctx, pull.Number, appendSection(pull.Body, repairNote(in.DefBranch, in.DefHead, from, to, conflicts, rg))); err != nil {
		return out, err
	}
	return out, nil
}

func trees(ctx context.Context, k Repairer, base, def, head string) (b, d, h map[string]Entry, err error) {
	for _, t := range []struct {
		commit string
		into   *map[string]Entry
	}{{base, &b}, {def, &d}, {head, &h}} {
		if *t.into, err = k.Tree(ctx, t.commit); err != nil {
			return nil, nil, nil, err
		}
	}
	return b, d, h, nil
}

// diffTrees compares the default branch tree def and the bot branch tree head
// against their merge base tree. A path conflicts when both sides changed it
// and now differ; both sides making the same change is not a conflict. take
// holds, for every other path only the bot branch changed, its entry at head,
// or nil when the bot branch deleted it: the changes to lay on def's tree.
func diffTrees(base, def, head map[string]Entry) (conflicts []string, take map[string]*Entry) {
	changed := func(side map[string]Entry, p string) bool {
		b, inBase := base[p]
		s, inSide := side[p]
		return inBase != inSide || b != s
	}
	take = map[string]*Entry{}
	paths := map[string]bool{}
	for _, t := range []map[string]Entry{base, head} {
		for p := range t {
			paths[p] = true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if !changed(head, p) {
			continue
		}
		h, inHead := head[p]
		if changed(def, p) {
			if d, inDef := def[p]; inDef != inHead || d != h {
				conflicts = append(conflicts, p)
			}
			continue
		}
		if inHead {
			take[p] = &h
		} else {
			take[p] = nil
		}
	}
	return conflicts, take
}

// CheckCoverage fails unless the pages of p and the pages left out are
// together the conflicting pages, which are sorted. A RegenerateFunc calls it
// before it calls the model.
func CheckCoverage(p *plan.Plan, left []LeftPage, conflicts []string) error {
	planned, out := planPaths(p), []string{}
	for _, l := range left {
		out = append(out, l.Path)
	}
	covered := slices.Concat(planned, out)
	slices.Sort(covered)
	if !slices.Equal(covered, conflicts) {
		return fmt.Errorf("the regeneration plan has pages %v and leaves out %v, the conflicting pages are %v", planned, out, conflicts)
	}
	return nil
}

// regeneratedFiles checks that rg covers exactly the conflicting pages, as
// planned or left out, and returns the content to commit for each page write
// changed, restamped or created, verified against the default branch tree.
func regeneratedFiles(rg *Regenerated, conflicts []string, def map[string]Entry) (map[string]File, error) {
	if err := CheckCoverage(rg.Plan, rg.Left, conflicts); err != nil {
		return nil, err
	}
	if err := Agree(rg.Plan, rg.Report); err != nil {
		return nil, err
	}
	return Verify(rg.Dir, def, pagesWith(rg.Report, write.ResultChanged, write.ResultRestamped), pagesWith(rg.Report, write.ResultCreated))
}

func planPaths(p *plan.Plan) []string {
	var out []string
	for _, pg := range p.Pages {
		out = append(out, pg.Path)
	}
	return out
}

// repairMessage names the range only when the pages were regenerated over it:
// from is empty for a regeneration from provenance.
func repairMessage(defBranch, branch, from, to string, rg *Regenerated) string {
	msg := fmt.Sprintf("okf: merge %s into %s\n", defBranch, branch)
	if rg == nil || len(rg.Plan.Pages) == 0 {
		return msg
	}
	how := fmt.Sprintf("over %s..%s", short(from), short(to))
	if from == "" {
		how = "from their provenance at " + short(to)
	}
	return msg + fmt.Sprintf("\nPages regenerated %s because both branches changed them: %s\n", how, strings.Join(planPaths(rg.Plan), ", "))
}

// repairNote is the PR body note of a repair. It has no range marker, so it
// is never read as a source range.
func repairNote(defBranch, defHead, from, to string, conflicts []string, rg *Regenerated) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### Conflict repair\n\nMerged `%s` at `%s` into the branch.\n", defBranch, short(defHead))
	if len(conflicts) == 0 {
		b.WriteString("\nNo page was changed on both branches.\n")
		return b.String()
	}
	if from == "" {
		fmt.Fprintf(&b, "\nPages changed on both branches, regenerated from their provenance at `%s` from the %s version of each, because the PR's source range cannot be used:\n\n", short(to), defBranch)
	} else {
		fmt.Fprintf(&b, "\nPages changed on both branches, regenerated over `%s..%s` from the %s version of each:\n\n", short(from), short(to), defBranch)
	}
	results := map[string]write.PageResult{}
	for _, pg := range rg.Report.Pages {
		results[pg.Path] = pg
	}
	left := map[string]string{}
	for _, l := range rg.Left {
		left[l.Path] = leftText(l.Reason, to)
	}
	for _, p := range conflicts {
		if why, ok := left[p]; ok {
			fmt.Fprintf(&b, "- kept: `%s` (%s; the %s version was kept)\n", p, why, defBranch)
			continue
		}
		pg := results[p]
		fmt.Fprintf(&b, "- %s: `%s`", pg.Result, p)
		switch {
		case pg.Result == write.ResultChanged || pg.Result == write.ResultCreated:
		case pg.Result == write.ResultRestamped:
			b.WriteString(" (content unchanged, provenance refreshed)")
		case pg.Reason != "":
			fmt.Fprintf(&b, " (%s; the %s version was kept)", pg.Reason, defBranch)
		default:
			fmt.Fprintf(&b, " (the %s version was kept)", defBranch)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// leftText says why a page was left out of a repair that ended at to.
func leftText(reason, to string) string {
	switch reason {
	case reconcile.SkipCurrent:
		return fmt.Sprintf("up to date at `%s`", short(to))
	case reconcile.SkipUnrouted:
		return fmt.Sprintf("no routed source path at `%s`", short(to))
	case reconcile.SkipAhead:
		return fmt.Sprintf("already ahead of `%s`", short(to))
	case LeftOverLimit:
		return "over the page limit, left to the next reconcile"
	}
	return reason
}

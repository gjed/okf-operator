package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	gogithub "github.com/google/go-github/v94/github"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/approve"
	"github.com/gjed/okf-operator/internal/cursor"
	"github.com/gjed/okf-operator/internal/gate"
	"github.com/gjed/okf-operator/internal/github"
	"github.com/gjed/okf-operator/internal/model"
	"github.com/gjed/okf-operator/internal/plan"
	"github.com/gjed/okf-operator/internal/propose"
	"github.com/gjed/okf-operator/internal/reconcile"
	"github.com/gjed/okf-operator/internal/review"
	"github.com/gjed/okf-operator/internal/routing"
	"github.com/gjed/okf-operator/internal/wif"
	"github.com/gjed/okf-operator/internal/write"
)

// Defaults for unset KnowledgeBase limits, the CLI defaults. The CRD applies
// the same ones to a limits block.
const (
	DefaultMaxPages         = 10
	DefaultMaxTokensPerPage = 16000
)

// limits are kb's limits with the defaults applied: an object stored under an
// older CRD has none.
func limits(kb *v1alpha1.KnowledgeBase) (maxPages, maxTokensPerPage int) {
	var l v1alpha1.Limits
	if kb.Spec.Limits != nil {
		l = *kb.Spec.Limits
	}
	return cmp.Or(int(l.MaxPages), DefaultMaxPages), cmp.Or(int(l.MaxTokensPerPage), DefaultMaxTokensPerPage)
}

// droppedPages are the pages rep, written with kb's limits, dropped.
func droppedPages(rep *write.Report, kb *v1alpha1.KnowledgeBase) []v1alpha1.DroppedPage {
	_, maxTokensPerPage := limits(kb)
	var out []v1alpha1.DroppedPage
	for _, pg := range rep.Pages {
		if pg.Result != write.ResultDropped {
			continue
		}
		d := v1alpha1.DroppedPage{Path: pg.Path, Reason: pg.Reason}
		if pg.Reason == write.ReasonOverBudget {
			d.MaxTokensPerPage = int32(maxTokensPerPage)
		}
		out = append(out, d)
	}
	return out
}

// Runner is the in-process Pipeline: it calls the stage packages directly,
// never the CLI.
//
// SIMPLIFIED: every stage runs in the controller process, so the Pod holds
// both Apps' keys and both model keys or access tokens. Upgrade path: a Job per run, with the
// review stages in their own Job, when each step needs separate Secrets.
type Runner struct {
	// Secrets reads Secrets, uncached.
	Secrets client.Reader
	// APIURL is the GitHub API base URL.
	APIURL string
	// Checkout materialises the knowledge checkout.
	Checkout Checkout
	// TempDir holds the per-run checkouts; "" is os.TempDir.
	TempDir string
	// ModelHTTP is the model clients' HTTP client; nil is the model default.
	ModelHTTP *http.Client
	// Federation gets the access tokens of models with a federation block; nil
	// when the controller does not know its own ServiceAccount.
	Federation *wif.Cache
	// MergePoll bounds the reads that wait for GitHub to compute a bot PR's
	// merge state and to move its branch; the zero value is github.Poll's default.
	MergePoll   github.Poll
	ToolVersion string
	Logger      *slog.Logger
	Now         func() time.Time

	gated gatedPlans
}

// gatedPlans remembers, per knowledge repo and source, the plan behind the
// bot PR head the controller last pushed, so later runs that push nothing
// can gate that head again.
//
// SIMPLIFIED: kept in memory, so after a restart a head is gated again only
// once a run pushes to it. Upgrade path: store the plan on kb-state.
type gatedPlans struct {
	mu sync.Mutex
	m  map[string]gatedPlan
}

type gatedPlan struct {
	head string
	plan *plan.Plan
}

func (g *gatedPlans) put(key, head string, p *plan.Plan) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.m == nil {
		g.m = map[string]gatedPlan{}
	}
	g.m[key] = gatedPlan{head: head, plan: p}
}

// get returns the plan behind head, if head is the one last pushed.
func (g *gatedPlans) get(key, head string) *plan.Plan {
	g.mu.Lock()
	defer g.mu.Unlock()
	if gp, ok := g.m[key]; ok && gp.head == head {
		return gp.plan
	}
	return nil
}

// run is the state of one Run.
type run struct {
	*Runner
	job     Job
	secrets *github.Secrets
	logger  *slog.Logger
	writer  github.Config
	kbRepo  string
	source  string
	out     Outcome
}

// fail wraps err as a RunError of stage with every known secret redacted.
func (r *run) fail(stage string, err error) error {
	// Only plan runs reach the write stage with too many pages: a reconcile
	// runs in batches, and a repair fails at its own stage.
	required := stage == StagePlan && reconcileRequired(err) || stage == StageWrite && errors.Is(err, write.ErrTooManyPages)
	return &RunError{
		Stage: stage, Msg: r.secrets.Redact(err.Error()), ReconcileRequired: required,
		HeadMoved: errors.Is(err, propose.ErrHeadMoved),
	}
}

// reconcileRequired reports whether a reconcile can continue where plan
// failed. A HEAD behind the cursor comes with ErrDiverged, but reconcile
// refuses it too.
func reconcileRequired(err error) bool {
	return errors.Is(err, plan.ErrIncomplete) || errors.Is(err, plan.ErrDiverged) && !errors.Is(err, plan.ErrBehind)
}

// stage runs fn in a child span named after stage, so the span annotations
// of the stage packages land on it as they land on a CLI command's span.
func stage[T any](ctx context.Context, r *run, name string, fn func(context.Context) (T, error)) (T, error) {
	ctx, span := otel.Tracer("okf-operator").Start(ctx, name)
	defer span.End()
	v, err := fn(ctx)
	if err != nil {
		err = r.fail(name, err)
		span.SetStatus(codes.Error, err.Error())
	}
	return v, err
}

// Run implements Pipeline.
func (rn *Runner) Run(ctx context.Context, job Job) (Outcome, error) {
	secrets := &github.Secrets{}
	r := &run{
		Runner:  rn,
		job:     job,
		secrets: secrets,
		logger: slog.New(github.NewRedactingHandler(rn.Logger.Handler(), secrets)).With(
			"source", job.Source.Spec.Repository, "knowledge_repo", job.KnowledgeBase.Spec.Repository, "mode", job.Mode),
		kbRepo: job.KnowledgeBase.Spec.Repository,
		source: job.Source.Spec.Repository,
	}
	err := r.pipeline(ctx)
	return r.out, err
}

func (r *run) provider(cfg github.Config, a github.Access) (*github.Provider, error) {
	return github.NewProvider(cfg, a, r.secrets, r.logger)
}

// botLogin resolves an App's bot user; a failure only costs the webhook's
// bot filter, so it is logged and ignored.
func (r *run) botLogin(ctx context.Context, cfg github.Config) string {
	p, err := r.provider(cfg, github.Access{})
	if err == nil {
		var slug string
		if slug, err = p.AppSlug(ctx); err == nil {
			return slug + "[bot]"
		}
	}
	r.logger.WarnContext(ctx, "resolve App bot login", "err", r.secrets.Redact(err.Error()))
	return ""
}

func (r *run) pipeline(ctx context.Context) error {
	kb, ns := r.job.KnowledgeBase, r.job.Source.Namespace
	var err error
	if r.writer, err = appConfig(ctx, r.Secrets, ns, kb.Spec.Writer.AppSecretRef, r.APIURL, r.secrets); err != nil {
		return r.fail(StageCredentials, err)
	}
	writer, err := r.model(ctx, kb.Spec.Writer.Model)
	if err != nil {
		return r.fail(StageCredentials, err)
	}
	if login := r.botLogin(ctx, r.writer); login != "" {
		r.out.BotLogins = append(r.out.BotLogins, login)
	}

	// One token per repo and role: the source repo never sees a write
	// permission, even when both repos share an owner.
	kbRead, err := r.provider(r.writer, readPRs(r.kbRepo))
	if err != nil {
		return r.fail(StageCredentials, err)
	}
	kbWrite, err := r.provider(r.writer, knowledgeAccess(r.kbRepo))
	if err != nil {
		return r.fail(StageCredentials, err)
	}
	srcRead, err := r.provider(r.writer, readPRs(r.source))
	if err != nil {
		return r.fail(StageCredentials, err)
	}

	knowledge := propose.GitHubKnowledge{Clients: kbRead, Repo: r.kbRepo}
	var defBranch, defHead string
	openPull := func(ctx context.Context) (*propose.Pull, error) {
		owner, _, _ := strings.Cut(r.kbRepo, "/")
		return knowledge.OpenPull(ctx, owner+":"+propose.Branch(r.source), defBranch)
	}
	// The routing map always comes from the default branch: a bot branch's
	// copy is as old as its PR and would miss routes added since.
	rm, err := stage(ctx, r, StageRouting, func(ctx context.Context) (*routing.Map, error) {
		var err error
		if defBranch, defHead, err = knowledge.DefaultBranch(ctx); err != nil {
			return nil, err
		}
		return routingMap(ctx, kbRead, r.kbRepo, defHead)
	})
	if err != nil {
		// Approvals of superseded heads must not wait for a valid map. Without
		// one, only the Source's spelling of the repo is known.
		if defBranch != "" {
			pull, perr := openPull(ctx)
			if perr != nil {
				r.logger.WarnContext(ctx, "look up the bot PR", "err", r.secrets.Redact(perr.Error()))
			} else if pull != nil {
				if derr := r.dismissSuperseded(ctx, pull, pull.HeadSHA); derr != nil {
					return derr
				}
			}
		}
		return err
	}
	// The bot branch, the cursor and the declined file have the repo's name as
	// the routing map spells it, which can differ in case from the Source's.
	if src := rm.Source(r.source); src != nil {
		r.source = src.Repo
	}

	if _, err := stage(ctx, r, StageDeclined, func(ctx context.Context) (int, error) {
		n, err := recordDeclined(ctx, kbWrite, r.kbRepo, r.source)
		if n > 0 {
			r.logger.InfoContext(ctx, "recorded declined bot PRs", "prs", n)
		}
		return n, err
	}); err != nil {
		return err
	}

	dir, err := os.MkdirTemp(r.TempDir, "okf-run-")
	if err != nil {
		return r.fail(StageCheckout, err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	repairs := propose.GitHubKnowledge{Clients: kbWrite, Repo: r.kbRepo, Poll: r.MergePoll}
	key := strings.ToLower(r.kbRepo + " " + r.source)
	// head is where the run builds: base is the open bot PR's head (after an
	// update-branch), else the default branch head. A PR that conflicts
	// (dirty) or whose rebuild box is ticked (rebuild) is checked out only once
	// it is repaired, so base is its old head until then. repaired is true when
	// this run moved the PR's head, by update-branch or by the repair commit.
	type head struct {
		base                     string
		pull                     *propose.Pull
		dirty, rebuild, repaired bool
	}
	h, err := stage(ctx, r, StageCheckout, func(ctx context.Context) (head, error) {
		pull, err := openPull(ctx)
		if err != nil {
			return head{}, err
		}
		h := head{base: defHead, pull: pull}
		if pull != nil {
			r.out.PR = &v1alpha1.PullRequest{Number: pull.Number, URL: pull.URL}
			if propose.RebuildRequested(pull.Body) {
				// The rebuild would throw an update-branch away.
				r.logger.InfoContext(ctx, "bot PR rebuild requested", "pr", pull.Number)
				h.base, h.rebuild = pull.HeadSHA, true
				return h, nil
			}
			synced, err := propose.SyncPull(ctx, repairs, r.source, pull)
			if err != nil {
				return head{}, err
			}
			r.logger.InfoContext(ctx, "bot PR merge state", "pr", pull.Number, "state", synced.State)
			h.base, h.dirty = synced.Head, synced.Dirty
			if synced.Head != pull.HeadSHA {
				h.repaired = true
				r.logger.InfoContext(ctx, "bot PR branch updated", "pr", pull.Number, "from", pull.HeadSHA, "to", synced.Head)
				// The plan behind the old head still describes the new one,
				// which only merges the default branch in.
				if gp := r.gated.get(key, pull.HeadSHA); gp != nil {
					r.gated.put(key, synced.Head, gp)
				}
			}
		}
		return h, nil
	})
	if err != nil {
		return err
	}
	if !h.dirty && !h.rebuild {
		// A moved head, whether this run's update-branch or an earlier run's
		// repair that failed afterwards, leaves approvals of the old head
		// behind. They go before anything else can fail.
		if err := r.dismissSuperseded(ctx, h.pull, h.base); err != nil {
			return err
		}
		if _, err := stage(ctx, r, StageCheckout, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, r.Checkout.Checkout(ctx, kbRead, r.kbRepo, h.base, dir)
		}); err != nil {
			return err
		}
	}

	cur := cursor.Reader{Clients: kbRead, KnowledgeRepo: r.kbRepo}
	differ := plan.GitHubDiffer{Clients: srcRead}
	// unplanned is true when no plan describes the repaired head.
	unplanned := false
	if h.dirty || h.rebuild {
		repairDir := ""
		var dropped []v1alpha1.DroppedPage
		defer func() {
			if repairDir != "" {
				_ = os.RemoveAll(repairDir)
			}
		}()
		rep, err := stage(ctx, r, StageRepair, func(ctx context.Context) (*propose.Repaired, error) {
			in := propose.RepairInput{
				Knowledge: repairs, Source: r.source, Pull: h.pull, DefBranch: defBranch, DefHead: defHead, Logger: r.logger,
				Regenerate: func(ctx context.Context, conflicts []string, from, to string) (*propose.Regenerated, error) {
					var err error
					if repairDir, err = os.MkdirTemp(r.TempDir, "okf-repair-"); err != nil {
						return nil, err
					}
					if err := r.Checkout.Checkout(ctx, kbRead, r.kbRepo, defHead, repairDir); err != nil {
						return nil, err
					}
					tree := reconcile.GitHubTree{Clients: srcRead}
					rg, err := r.regenerate(ctx, rm, differ, tree, writer, repairDir, conflicts, from, to, h.rebuild)
					if err == nil {
						dropped = droppedPages(rg.Report, kb)
						for _, l := range rg.Left {
							if l.Reason == propose.LeftOverLimit {
								dropped = append(dropped, v1alpha1.DroppedPage{Path: l.Path, Reason: l.Reason})
							}
						}
					}
					return rg, err
				},
			}
			if h.rebuild {
				return propose.Rebuild(ctx, in, r.secrets.Redact)
			}
			return propose.Repair(ctx, in)
		})
		// A Repaired value means the repair was pushed, even with an error. A
		// page that keeps the PR's version is not stale.
		if rep != nil {
			r.out.RepairDropped = slices.DeleteFunc(dropped, func(d v1alpha1.DroppedPage) bool { return slices.Contains(rep.Kept, d.Path) })
		}
		if err != nil {
			return err
		}
		if err := r.dismissSuperseded(ctx, h.pull, rep.Head); err != nil {
			return err
		}
		if _, err := stage(ctx, r, StageCheckout, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, r.Checkout.Checkout(ctx, kbRead, r.kbRepo, rep.Head, dir)
		}); err != nil {
			return err
		}
		// No plan describes pages regenerated from their provenance, or pages
		// of the old head that a rebuild kept, so that head goes to a human.
		unplanned = rep.FromProvenance || len(rep.Kept) > 0
		p := rep.Plan
		if p == nil && !unplanned {
			p = r.gated.get(key, h.pull.HeadSHA)
		}
		// Without a plan, a rebuild also drops the one of the old head.
		if p != nil || h.rebuild {
			r.gated.put(key, rep.Head, p)
		}
		h.base, h.repaired = rep.Head, true
	}
	var p *plan.Plan
	// progress is set when this run is a later batch of a reconcile.
	var progress v1alpha1.ReconcileProgress
	if r.job.Mode == v1alpha1.ModeReconcile {
		if pr := r.job.Source.Status.ReconcileProgress; pr != nil {
			progress = *pr
		}
		maxPages, _ := limits(r.job.KnowledgeBase)
		p, err = stage(ctx, r, StageReconcile, func(ctx context.Context) (*plan.Plan, error) {
			return reconcile.Build(ctx, r.source, progress.Commit, reconcile.Deps{
				Routing: rm, Cursor: cur, Differ: differ, Tree: reconcile.GitHubTree{Clients: srcRead},
				KnowledgeDir: dir, Logger: r.logger, MaxPages: maxPages, After: progress.After,
			})
		})
	} else {
		p, err = stage(ctx, r, StagePlan, func(ctx context.Context) (*plan.Plan, error) {
			return plan.Build(ctx, r.source, "", plan.Deps{
				Routing: rm, Cursor: cur, Differ: differ, Pages: plan.DirPages(dir), Logger: r.logger,
			})
		})
	}
	if err != nil {
		return err
	}

	rep, err := stage(ctx, r, StageWrite, func(ctx context.Context) (*write.Report, error) {
		return write.Run(ctx, p, r.writeDeps(differ, writer, dir))
	})
	if err != nil {
		return err
	}

	res, err := stage(ctx, r, StagePropose, func(ctx context.Context) (*propose.Result, error) {
		return propose.Run(ctx, p, rep, propose.Deps{
			Knowledge:     propose.GitHubKnowledge{Clients: kbWrite, Repo: r.kbRepo},
			SourcePRs:     propose.GitHubSourcePRs{Differ: differ},
			Cursor:        cursor.Writer{Clients: kbWrite, KnowledgeRepo: r.kbRepo},
			KnowledgeRepo: r.kbRepo,
			KnowledgeDir:  dir,
			Base:          h.base,
			RebuildBox:    true,
			Logger:        r.logger,
		})
	})
	if err != nil {
		return err
	}
	r.out.Cursor, r.out.AtHead = p.From, true
	if p.Reconcile != nil {
		r.examined(ctx, differ, p, progress)
	}
	r.out.Dropped = droppedPages(rep, kb)
	if res.CursorAdvanced {
		r.out.Cursor = res.To
	}
	if res.PR != nil {
		r.out.PR = &v1alpha1.PullRequest{Number: res.PR.Number, URL: res.PR.URL}
	}
	r.out.Proposed = res.Action == propose.ActionOpened || res.Action == propose.ActionUpdated
	if !r.out.Proposed {
		// h.base is no longer the PR's head, or the PR is closed: there is no
		// plan for what is there now.
		if res.HeadMoved {
			return nil
		}
		// Nothing was pushed: gate the head with the plan behind it, so a
		// policy change on the base dismisses an approval that no longer
		// holds. A head this run's repair moved lost the approval of the old
		// head, so it goes through review and approval again, with the plan
		// of the whole range.
		if gp := r.gated.get(key, h.base); gp != nil && r.out.PR != nil {
			s := &githubPRStages{run: r, pr: r.out.PR.Number, plan: gp, kbRead: kbRead, srcRead: srcRead}
			if h.repaired {
				r.logger.InfoContext(ctx, "reviewing the repaired bot PR head", "pr", s.pr, "head_sha", h.base)
				return gateAndApprove(ctx, s, &r.out)
			}
			return regate(ctx, s, &r.out)
		}
		return nil
	}
	// A reconcile PR always goes to a human, and so does a PR this run
	// repaired without a plan for its whole head.
	if p.Version != plan.Version || res.PR == nil || unplanned {
		return nil
	}
	r.gated.put(key, res.Commit, p)
	return gateAndApprove(ctx, &githubPRStages{run: r, pr: res.PR.Number, plan: p, kbRead: kbRead, srcRead: srcRead}, &r.out)
}

// examined records which pages the proposed reconcile plan p looked at, and
// where the next batch starts when p left pages.
func (r *run) examined(ctx context.Context, differ plan.GitHubDiffer, p *plan.Plan, progress v1alpha1.ReconcileProgress) {
	r.out.Examined = &PageRange{After: progress.After}
	if left := p.Reconcile.PagesLeft; left > 0 {
		last := p.Pages[len(p.Pages)-1].Path
		r.out.Examined.Through = last
		r.out.Progress = &v1alpha1.ReconcileProgress{
			Repository: r.job.Source.Spec.Repository, KnowledgeRepository: r.job.KnowledgeBase.Spec.Repository,
			Commit: p.To, After: last, PagesLeft: int32(min(left, math.MaxInt32)),
		}
		r.out.AtHead = false
		return
	}
	if progress.Commit == "" {
		return
	}
	// The source may have moved while the batches ran.
	head, err := differ.Head(ctx, r.source)
	if err != nil {
		r.logger.WarnContext(ctx, "read source HEAD", "err", r.secrets.Redact(err.Error()))
	}
	r.out.AtHead = err == nil && head == p.To
}

// dismissSuperseded dismisses the review App's approvals of every commit of
// the open bot PR but head, its current head. It does nothing without a PR.
// Every run does it, so an approval left by a run that failed after it moved
// the head, or by a failed dismissal, is cleared by the next run.
func (r *run) dismissSuperseded(ctx context.Context, pull *propose.Pull, head string) error {
	if pull == nil {
		return nil
	}
	n, err := (&githubPRStages{run: r, pr: pull.Number}).DismissExcept(ctx, head, dismissSuperseded)
	r.out.Dismissed += n
	return err
}

// regate runs the deterministic gate on a head the controller gated before
// and dismisses the review App's approvals of it when the gate now fails. It
// never reviews or approves again.
func regate(ctx context.Context, s prStages, out *Outcome) error {
	rep, err := s.Gate(ctx, nil)
	if err != nil || rep.Pass {
		return err
	}
	n, err := s.Dismiss(ctx, rep.HeadSHA, dismissGateFailed)
	out.Dismissed += n
	return err
}

// writeDeps are the inputs of write.Run on the checkout in dir.
func (r *run) writeDeps(differ plan.GitHubDiffer, writer *model.Client, dir string) write.Deps {
	m := r.job.KnowledgeBase.Spec.Writer.Model
	maxPages, maxTokensPerPage := limits(r.job.KnowledgeBase)
	return write.Deps{
		Source:           differ,
		Model:            writer,
		Validator:        write.BaseValidator{},
		KnowledgeDir:     dir,
		ModelName:        m.Name,
		ToolVersion:      r.ToolVersion,
		MaxPages:         maxPages,
		MaxTokensPerPage: maxTokensPerPage,
		Now:              r.Now,
		Logger:           r.logger,
	}
}

// fixedCursor is a plan.CursorReader that holds one commit, so a plan can be
// built over a range other than the real cursor's. It never writes.
type fixedCursor string

func (c fixedCursor) Read(context.Context, string) (string, bool, error) { return string(c), true, nil }

// regenerate runs write for the conflicting pages only, at most maxPages of
// them, in the checkout of the default branch head in dir. The routing map is
// the default branch's, so the plan covers the pages routed today. It plans
// them over the source range from..to and returns the plan of the whole range,
// which is the plan behind the repaired head. When from is empty, or the range
// is incomplete or diverged, it reconciles the pages at to instead.
//
// For a rebuild, conflicts are all paths the PR changed. It then writes every
// page of the range, or those of conflicts that are routed pages, and leaves
// the other paths to propose.Rebuild.
func (r *run) regenerate(ctx context.Context, rm *routing.Map, differ plan.GitHubDiffer, tree reconcile.TreeLister, writer *model.Client, dir string, conflicts []string, from, to string, rebuild bool) (*propose.Regenerated, error) {
	var full, sub *plan.Plan
	var left []propose.LeftPage
	if from != "" {
		p, err := plan.Build(ctx, r.source, to, plan.Deps{
			Routing: rm, Cursor: fixedCursor(from), Differ: differ, Pages: plan.DirPages(dir), Logger: r.logger,
		})
		switch {
		case errors.Is(err, plan.ErrIncomplete) || errors.Is(err, plan.ErrDiverged):
			r.logger.InfoContext(ctx, "bot PR range cannot be planned: regenerating from provenance",
				"from", from, "to", to, "reason", r.secrets.Redact(err.Error()))
		case err != nil:
			return nil, err
		default:
			full, sub = p, new(*p)
			sub.Pages = nil
			for _, pg := range p.Pages {
				if rebuild || slices.Contains(conflicts, pg.Path) {
					sub.Pages = append(sub.Pages, pg)
				}
			}
		}
	}
	maxPages, _ := limits(r.job.KnowledgeBase)
	if full == nil {
		var err error
		sub, err = reconcile.Build(ctx, r.source, to, reconcile.Deps{
			Routing: rm, Cursor: fixedCursor(to), Differ: differ, Tree: tree, KnowledgeDir: dir, Logger: r.logger,
			Only: conflicts, Rewrite: rebuild,
			Skipped: func(page, reason string) {
				left = append(left, propose.LeftPage{Path: page, Reason: reason})
			},
		})
		if err != nil {
			return nil, err
		}
	}
	left = append(left, capPages(sub, maxPages)...)
	// Refuse before the model is called for the other pages.
	if !rebuild {
		if err := propose.CheckCoverage(sub, left, conflicts); err != nil {
			return nil, err
		}
	}
	rep, err := write.Run(ctx, sub, r.writeDeps(differ, writer, dir))
	if err != nil {
		return nil, err
	}
	return &propose.Regenerated{Plan: sub, Full: full, Left: left, Report: rep, Dir: dir}, nil
}

// capPages takes out of p, whose pages are in path order, the update and
// create pages after the first maxPages and returns them. A missing page costs
// no model call, as in write.
func capPages(p *plan.Plan, maxPages int) []propose.LeftPage {
	var over []propose.LeftPage
	calls := 0
	p.Pages = slices.DeleteFunc(p.Pages, func(pg plan.Page) bool {
		if pg.State == plan.StateMissing {
			return false
		}
		if calls++; calls <= maxPages {
			return false
		}
		over = append(over, propose.LeftPage{Path: pg.Path, Reason: propose.LeftOverLimit})
		return true
	})
	return over
}

// model is the client of one identity's model, with its API key read or, for a
// federation block, its first access token exchanged.
func (r *run) model(ctx context.Context, m v1alpha1.Model) (*model.Client, error) {
	c := &model.Client{BaseURL: m.BaseURL, Model: m.Name, HTTP: r.ModelHTTP, Redact: r.secrets.Redact}
	f := m.Federation
	if f == nil {
		var err error
		c.APIKey, err = modelKey(ctx, r.Secrets, r.job.Source.Namespace, m.APIKeySecretRef, r.secrets)
		return c, err
	}
	// The CRD rejects both, but one from an older release does not.
	if m.APIKeySecretRef != nil {
		return nil, fmt.Errorf("model %s sets both apiKeySecretRef and federation", m.Name)
	}
	if !anthropicURL(m.BaseURL) {
		return nil, fmt.Errorf("model %s sets federation, so its baseURL must be on https://api.anthropic.com", m.Name)
	}
	if r.Federation == nil {
		return nil, fmt.Errorf("model %s sets federation, which needs %s and %s: enable workloadIdentity in the chart",
			m.Name, EnvPodNamespace, EnvServiceAccount)
	}
	c.Token = func(ctx context.Context) (string, error) {
		return r.Federation.Token(ctx, *f, r.secrets.Add)
	}
	// A refused token is not served again, so a corrected rule takes effect
	// with the next run.
	c.Refused = func(token string) { r.Federation.Drop(*f, token) }
	// Exchange now, so a wrong rule fails before the work that needs the model.
	_, err := c.Token(ctx)
	return c, err
}

// prStages are the steps after propose for a version 1 plan.
type prStages interface {
	Gate(ctx context.Context, rv *gate.Review) (*gate.Report, error)
	Review(ctx context.Context) (*gate.Review, error)
	Approve(ctx context.Context, rep *gate.Report) (bool, error)
	Dismiss(ctx context.Context, head, why string) (int, error)
}

// gateAndApprove runs the deterministic gate, then the review, the gate with
// the review and approve. The deterministic gate goes first so a PR that can
// never auto-merge costs no reviewer tokens. Every failing gate dismisses
// the review App's approvals of the evaluated head.
func gateAndApprove(ctx context.Context, s prStages, out *Outcome) error {
	var rv *gate.Review
	for _, withReview := range []bool{false, true} {
		if withReview {
			var err error
			if rv, err = s.Review(ctx); err != nil {
				return err
			}
		}
		rep, err := s.Gate(ctx, rv)
		if err != nil {
			return err
		}
		if !rep.Pass {
			n, err := s.Dismiss(ctx, rep.HeadSHA, dismissGateFailed)
			out.Dismissed += n
			return err
		}
		if withReview {
			ok, err := s.Approve(ctx, rep)
			out.Approved = ok
			return err
		}
	}
	return nil
}

// githubPRStages implements prStages with the stage packages. Gate and review
// read GitHub as the writer App, which can read the source repo; the review
// App, installed on the knowledge repo only, only approves and dismisses.
type githubPRStages struct {
	*run
	pr              int
	plan            *plan.Plan
	kbRead, srcRead github.Clients

	reviewApp   *github.Provider
	reviewLogin string
}

func (g *githubPRStages) Gate(ctx context.Context, rv *gate.Review) (*gate.Report, error) {
	return stage(ctx, g.run, StageGate, func(ctx context.Context) (*gate.Report, error) {
		return gate.Evaluate(ctx, gate.Deps{
			Reader:  gate.GitHubReader{Clients: g.kbRead},
			Commits: gate.GitHubCommits{Clients: g.srcRead},
			Review:  rv,
		}, g.kbRepo, g.pr, g.plan)
	})
}

func (g *githubPRStages) Review(ctx context.Context) (*gate.Review, error) {
	return stage(ctx, g.run, StageReview, func(ctx context.Context) (*gate.Review, error) {
		m := g.job.KnowledgeBase.Spec.Reviewer.Model
		reviewer, err := g.model(ctx, m)
		if err != nil {
			return nil, err
		}
		_, maxTokensPerPage := limits(g.job.KnowledgeBase)
		res, err := review.Run(ctx, review.Deps{
			Reader:           gate.GitHubReader{Clients: g.kbRead},
			Source:           plan.GitHubDiffer{Clients: g.srcRead},
			Model:            reviewer,
			ModelName:        m.Name,
			MaxTokensPerPage: maxTokensPerPage,
			Logger:           g.logger,
		}, g.kbRepo, g.pr, g.plan)
		if err != nil {
			return nil, err
		}
		in := res.GateInput()
		return &in, nil
	})
}

// reviewer loads the review App on first use, after propose.
func (g *githubPRStages) reviewer(ctx context.Context) (*github.Provider, string, error) {
	if g.reviewApp != nil {
		return g.reviewApp, g.reviewLogin, nil
	}
	cfg, err := appConfig(ctx, g.Secrets, g.job.Source.Namespace, g.job.KnowledgeBase.Spec.Reviewer.AppSecretRef, g.APIURL, g.secrets)
	if err != nil {
		return nil, "", err
	}
	p, err := g.provider(cfg, github.Access{
		Repos: []string{g.kbRepo},
		Permissions: gogithub.InstallationPermissions{
			Contents: new("read"), Metadata: new("read"), PullRequests: new("write"),
		},
	})
	if err != nil {
		return nil, "", err
	}
	login := g.botLogin(ctx, cfg)
	if login == "" {
		return nil, "", errors.New("cannot resolve the review App's bot login")
	}
	g.out.BotLogins = append(g.out.BotLogins, login)
	g.reviewApp, g.reviewLogin = p, login
	return p, login, nil
}

func (g *githubPRStages) Approve(ctx context.Context, rep *gate.Report) (bool, error) {
	return stage(ctx, g.run, StageApprove, func(ctx context.Context) (bool, error) {
		p, _, err := g.reviewer(ctx)
		if err != nil {
			return false, err
		}
		out, err := approve.Run(ctx, approve.GitHub{Clients: p}, g.kbRepo, g.pr, rep)
		if err != nil {
			return false, err
		}
		g.logger.InfoContext(ctx, "approval decided", "pr", out.PR, "head_sha", out.HeadSHA, "approved", out.Approved, "reason", out.Reason)
		return out.Approved, nil
	})
}

// DismissExcept dismisses the review App's approvals of every commit but keep.
func (g *githubPRStages) DismissExcept(ctx context.Context, keep, why string) (int, error) {
	return stage(ctx, g.run, StageDismiss, func(ctx context.Context) (int, error) {
		p, login, err := g.reviewer(ctx)
		if err != nil {
			return 0, err
		}
		n, err := dismissExcept(ctx, p, g.kbRepo, g.pr, keep, login, why)
		if n > 0 {
			g.logger.InfoContext(ctx, "dismissed approvals of superseded heads", "pr", g.pr, "head_sha", keep, "dismissed", n)
		}
		return n, err
	})
}

func (g *githubPRStages) Dismiss(ctx context.Context, head, why string) (int, error) {
	return stage(ctx, g.run, StageDismiss, func(ctx context.Context) (int, error) {
		p, login, err := g.reviewer(ctx)
		if err != nil {
			return 0, err
		}
		n, err := dismissStale(ctx, p, g.kbRepo, g.pr, head, login, why)
		if n > 0 {
			g.logger.InfoContext(ctx, "dismissed stale approvals", "pr", g.pr, "head_sha", head, "dismissed", n)
		}
		return n, err
	})
}

// routingMap reads the routing map of the knowledge repo kbRepo at sha.
func routingMap(ctx context.Context, clients github.Clients, kbRepo, sha string) (*routing.Map, error) {
	data, found, err := gate.GitHubReader{Clients: clients}.File(ctx, kbRepo, sha, routing.DefaultPath)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%s is missing from %s@%s", routing.DefaultPath, kbRepo, sha)
	}
	m, err := routing.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("routing map %s: %w", routing.DefaultPath, err)
	}
	return m, nil
}

// readPRs is read-only contents, metadata and pull requests on one repo.
func readPRs(repo string) github.Access {
	return github.Access{
		Repos: []string{repo},
		Permissions: gogithub.InstallationPermissions{
			Contents: new("read"), Metadata: new("read"), PullRequests: new("read"),
		},
	}
}

// knowledgeAccess is what propose and the declined bookkeeping need on the
// knowledge repo.
func knowledgeAccess(repo string) github.Access {
	return github.Access{
		Repos: []string{repo},
		Permissions: gogithub.InstallationPermissions{
			Contents: new("write"), Metadata: new("read"), PullRequests: new("write"),
		},
	}
}

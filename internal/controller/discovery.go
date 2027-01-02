package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	gogithub "github.com/google/go-github/v94/github"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github"
	"github.com/gjed/okf-operator/internal/propose"
	"github.com/gjed/okf-operator/internal/routing"
)

const (
	// DefaultDiscoveryInterval is the interval of a discovery block without
	// one. The CRD applies the same default.
	DefaultDiscoveryInterval = time.Hour
	// discoveryRetry is the wait after a failed discovery and while repos wait
	// for a place, unless the interval is shorter.
	discoveryRetry = 5 * time.Minute
	// maxOnboarding is how many created Sources may be onboarding at a time,
	// because each one opens a PR that someone has to review.
	//
	// SIMPLIFIED: fixed. Upgrade path: a field in KnowledgeBase spec.discovery.
	maxOnboarding = 5
	// maxListedRepos bounds each list of repos in the status and the condition.
	maxListedRepos = 20
)

// DiscoveryReconciler creates a Source for each repo that matches the
// discovery block of a KnowledgeBase, and deletes the ones it created that no
// longer match. It reads everything first: a run that cannot read one part
// changes nothing.
type DiscoveryReconciler struct {
	Client client.Client
	// Reader reads KnowledgeBases, Sources and Secrets, uncached: a run must
	// see the Sources the one before it created.
	Reader   client.Reader
	Recorder events.EventRecorder
	// APIURL is the GitHub API base URL.
	APIURL string
	Logger *slog.Logger
	Now    func() time.Time
}

// discoveryRun is the state of one run.
type discoveryRun struct {
	*DiscoveryReconciler
	kb      *v1alpha1.KnowledgeBase
	secrets *github.Secrets
	logger  *slog.Logger
	// own are the Sources discovery created for kb, and manual the repos, in
	// lower case, of kb's other Sources.
	own    []v1alpha1.Source
	manual map[string]bool
	// status is kb's next status. It keeps the old numbers until the run has
	// read everything.
	status           v1alpha1.KnowledgeBaseStatus
	complete         bool // the run has read everything
	created, deleted int
	// unrouted counts the matching repos without a route, and taken are the
	// repos whose Source name belongs to another object.
	unrouted int
	taken    []string
}

// Reconcile runs discovery for one KnowledgeBase.
func (r *DiscoveryReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	kb := &v1alpha1.KnowledgeBase{}
	if err := r.Reader.Get(ctx, req.NamespacedName, kb); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if kb.DeletionTimestamp != nil {
		return ctrl.Result{}, nil // Kubernetes removes the Sources it owns
	}
	secrets := &github.Secrets{}
	d := &discoveryRun{
		DiscoveryReconciler: r, kb: kb, secrets: secrets, status: *kb.Status.DeepCopy(), manual: map[string]bool{},
		logger: slog.New(github.NewRedactingHandler(r.Logger.Handler(), secrets)).With(
			"knowledge_base", req.String(), "knowledge_repo", kb.Spec.Repository),
	}
	list := &v1alpha1.SourceList{}
	if err := r.Reader.List(ctx, list, client.InNamespace(kb.Namespace)); err != nil {
		return ctrl.Result{}, err
	}
	for _, s := range list.Items {
		if createdFor(&s, kb) {
			d.own = append(d.own, s)
		} else if s.Spec.KnowledgeBaseRef.Name == kb.Name {
			d.manual[strings.ToLower(s.Spec.Repository)] = true
		}
	}
	// An empty status means discovery never ran or has cleaned up: a Source with
	// an owner reference to kb is then not one it created.
	if kb.Spec.Discovery == nil && reflect.DeepEqual(kb.Status, v1alpha1.KnowledgeBaseStatus{}) {
		return ctrl.Result{}, nil
	}

	ctx, span := otel.Tracer("okf-operator").Start(ctx, "controller discovery", trace.WithNewRoot())
	defer span.End()
	runErr := d.run(ctx)
	outcome := "success"
	if runErr != nil {
		outcome = "failure"
		span.SetStatus(codes.Error, runErr.Error())
	}
	span.SetAttributes(
		attribute.String(attrKB, kb.Spec.Repository),
		attribute.String(attrOutcome, outcome),
		attribute.Int(attrCreated, d.created),
		attribute.Int(attrDeleted, d.deleted),
	)
	if d.complete {
		span.SetAttributes(
			attribute.Int(attrMatched, int(d.status.MatchingRepositories)),
			attribute.Int(attrWaiting, int(d.status.WaitingRepositories)),
		)
	}
	if err := d.finish(ctx, runErr); err != nil {
		return ctrl.Result{}, err
	}

	if kb.Spec.Discovery == nil {
		if runErr != nil {
			return ctrl.Result{RequeueAfter: discoveryRetry}, nil
		}
		return ctrl.Result{}, nil
	}
	after := duration(kb.Spec.Discovery.Interval, DefaultDiscoveryInterval)
	if after <= 0 {
		after = DefaultDiscoveryInterval
	}
	if runErr != nil || d.status.WaitingRepositories > 0 {
		after = min(after, discoveryRetry)
	}
	return ctrl.Result{RequeueAfter: after}, nil
}

// fail wraps err as a RunError of stage with every known secret redacted.
func (d *discoveryRun) fail(stage string, err error) error {
	return &RunError{Stage: stage, Msg: d.secrets.Redact(err.Error())}
}

func (d *discoveryRun) run(ctx context.Context) error {
	if d.kb.Spec.Discovery == nil {
		for i := range d.own {
			if err := d.delete(ctx, &d.own[i]); err != nil {
				return err
			}
		}
		d.status = v1alpha1.KnowledgeBaseStatus{}
		return nil
	}
	matching, rm, open, err := d.read(ctx)
	if err != nil {
		return err
	}

	d.complete = true

	// wanted are the repos that get a created Source, by its name.
	wanted := map[string]string{}
	var names, unrouted []string
	for _, repo := range matching {
		switch {
		case rm.Source(repo) == nil:
			unrouted = append(unrouted, repo)
		case !d.manual[strings.ToLower(repo)]:
			name := sourceName(d.kb.Name, repo)
			wanted[name] = repo
			names = append(names, name)
		}
	}
	var unwanted, onboarded []*v1alpha1.Source
	var onboarding []string
	for i := range d.own {
		s := &d.own[i]
		// An edited or copied Source does not stand in for the one discovery
		// would create, or the repo could end up with two.
		if s.Spec.KnowledgeBaseRef.Name != d.kb.Name || !strings.EqualFold(wanted[s.Name], s.Spec.Repository) {
			unwanted = append(unwanted, s)
			continue
		}
		delete(wanted, s.Name)
		switch {
		case s.Status.OnboardedTime != nil:
		// An update PR opened between the merge of the first PR and this run
		// looks the same, so the place stays taken until that one is closed too.
		// The branch has the routing map's spelling of the repo, not GitHub's.
		case s.Status.LastReconcileTime == nil || open[propose.Branch(rm.Source(s.Spec.Repository).Repo)]:
			onboarding = append(onboarding, s.Spec.Repository)
		default:
			onboarded = append(onboarded, s)
		}
	}
	names = slices.DeleteFunc(names, func(name string) bool { return wanted[name] == "" })

	d.unrouted = len(unrouted)
	d.status.MatchingRepositories = int32(len(matching))
	d.status.UnroutedRepositories = unrouted[:min(len(unrouted), maxListedRepos)]
	d.status.WaitingRepositories = int32(len(names))
	d.status.OnboardingRepositories = onboarding

	for _, s := range unwanted {
		if err := d.delete(ctx, s); err != nil {
			return err
		}
	}
	for _, s := range onboarded {
		base := s.DeepCopy()
		s.Status.OnboardedTime = new(metav1.NewTime(d.Now()))
		if err := d.Client.Status().Patch(ctx, s, client.MergeFrom(base)); client.IgnoreNotFound(err) != nil {
			return d.fail(StageOnboard, fmt.Errorf("update the status of Source %s: %w", s.Name, err))
		}
	}
	for _, name := range names {
		if len(d.status.OnboardingRepositories) >= maxOnboarding {
			break
		}
		if err := d.create(ctx, name, wanted[name]); err != nil {
			return err
		}
		d.status.WaitingRepositories--
	}
	return nil
}

// read returns the full names of the matching repos in alphabetical order, the
// routing map and the branches of the knowledge repo that have an open PR.
func (d *discoveryRun) read(ctx context.Context) ([]string, *routing.Map, map[string]bool, error) {
	kbRepo := d.kb.Spec.Repository
	cfg, err := appConfig(ctx, d.Reader, d.kb.Namespace, d.kb.Spec.Writer.AppSecretRef, d.APIURL, d.secrets)
	if err != nil {
		return nil, nil, nil, d.fail(StageCredentials, err)
	}
	installation, err := github.NewProvider(cfg, github.ListInstallation(), d.secrets, d.logger)
	if err != nil {
		return nil, nil, nil, d.fail(StageCredentials, err)
	}
	knowledge, err := github.NewProvider(cfg, readPRs(kbRepo), d.secrets, d.logger)
	if err != nil {
		return nil, nil, nil, d.fail(StageCredentials, err)
	}

	repos, err := github.InstallationRepos(ctx, installation, d.kb.Spec.Discovery.Owner)
	if err != nil {
		return nil, nil, nil, d.fail(StageListing, err)
	}
	var matching []string
	for _, r := range repos {
		if repoMatches(r, d.kb.Spec.Discovery, kbRepo) {
			matching = append(matching, r.GetFullName())
		}
	}
	slices.SortFunc(matching, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })

	_, head, err := propose.GitHubKnowledge{Clients: knowledge, Repo: kbRepo}.DefaultBranch(ctx)
	if err != nil {
		return nil, nil, nil, d.fail(StageRouting, err)
	}
	rm, err := routingMap(ctx, knowledge, kbRepo, head)
	if err != nil {
		return nil, nil, nil, d.fail(StageRouting, err)
	}
	// After the Sources were read: a reconcile that finishes in between counts
	// as onboarding for one more run, and never as done while its PR is open.
	open, err := openBranches(ctx, knowledge, kbRepo)
	if err != nil {
		return nil, nil, nil, d.fail(StagePulls, err)
	}
	return matching, rm, open, nil
}

// repoMatches reports whether r has all topics and property values of d and can be
// a source of the knowledge repo kbRepo.
func repoMatches(r *gogithub.Repository, d *v1alpha1.Discovery, kbRepo string) bool {
	owner, _, _ := strings.Cut(r.GetFullName(), "/")
	if !strings.EqualFold(owner, d.Owner) || strings.EqualFold(r.GetFullName(), kbRepo) || r.GetArchived() || r.GetDisabled() {
		return false
	}
	for _, t := range d.Topics {
		if !slices.Contains(r.Topics, t) {
			return false
		}
	}
	for name, want := range d.Properties {
		got := r.CustomProperties[name]
		if values, ok := got.([]any); ok {
			if !slices.Contains(values, any(want)) {
				return false
			}
		} else if got != any(want) {
			return false
		}
	}
	return true
}

// openBranches returns the branches of repo itself, not of its forks, that are
// the head of an open PR.
func openBranches(ctx context.Context, clients github.Clients, repo string) (map[string]bool, error) {
	owner, name, _ := strings.Cut(repo, "/")
	c, err := clients.ClientFor(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	opts := &gogithub.PullRequestListOptions{State: "open", ListOptions: gogithub.ListOptions{PerPage: 100}}
	for {
		prs, resp, err := c.PullRequests.List(ctx, owner, name, opts)
		if err != nil {
			return nil, fmt.Errorf("list open PRs in %s: %w", repo, err)
		}
		for _, pr := range prs {
			// By ID: the repo may have been renamed. A deleted fork has none.
			if pr.GetHead().GetRepo().GetID() == pr.GetBase().GetRepo().GetID() {
				out[pr.GetHead().GetRef()] = true
			}
		}
		if resp.NextPage == 0 {
			return out, nil
		}
		opts.Page = resp.NextPage
	}
}

var notInName = regexp.MustCompile(`[^a-z0-9]+`)

// sourceName is the name of the Source that discovery creates for repo: the
// KnowledgeBase, the repo's name and a hash of both, which keeps apart what
// the cut and the replaced characters make equal. It has at most 63 characters.
func sourceName(kb, repo string) string {
	part := func(s string, n int) string {
		s = strings.Trim(notInName.ReplaceAllString(strings.ToLower(s), "-"), "-")
		return strings.Trim(s[:min(len(s), n)], "-")
	}
	_, name, _ := strings.Cut(repo, "/")
	sum := sha256.Sum256([]byte(strings.ToLower(kb + "/" + repo)))
	parts := []string{part(kb, 20), part(name, 33), hex.EncodeToString(sum[:4])}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "-")
}

// create creates the Source name for repo. A name that another object has is
// reported and no failure.
func (d *discoveryRun) create(ctx context.Context, name, repo string) error {
	err := d.Client.Create(ctx, &v1alpha1.Source{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: d.kb.Namespace, Name: name,
			// Without controller and blockOwnerDeletion: the latter can need a
			// permission on finalizers.
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: v1alpha1.GroupVersion.String(), Kind: "KnowledgeBase", Name: d.kb.Name, UID: d.kb.UID,
			}},
		},
		Spec: v1alpha1.SourceSpec{Repository: repo, KnowledgeBaseRef: v1alpha1.KnowledgeBaseRef{Name: d.kb.Name}},
	})
	if apierrors.IsAlreadyExists(err) {
		d.taken = append(d.taken, fmt.Sprintf("%s (%s)", repo, name))
		return nil
	}
	if err != nil {
		return d.fail(StageCreate, changeError("create", name, err))
	}
	d.created++
	d.status.OnboardingRepositories = append(d.status.OnboardingRepositories, repo)
	d.logger.InfoContext(ctx, "Source created", "source", d.kb.Namespace+"/"+name, "source_repo", repo)
	return nil
}

// delete deletes s, unless another object took its name since it was read.
func (d *discoveryRun) delete(ctx context.Context, s *v1alpha1.Source) error {
	if s.DeletionTimestamp != nil {
		return nil
	}
	err := d.Client.Delete(ctx, s, client.Preconditions{UID: &s.UID})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	if err != nil {
		return d.fail(StageDelete, changeError("delete", s.Name, err))
	}
	d.deleted++
	d.logger.InfoContext(ctx, "Source deleted", "source", s.Namespace+"/"+s.Name, "source_repo", s.Spec.Repository)
	return nil
}

// changeError names the chart value behind a missing permission. It keeps err,
// because a quota or an admission webhook answers the same status.
func changeError(verb, name string, err error) error {
	if apierrors.IsForbidden(err) {
		return fmt.Errorf("%s Source %s: forbidden, the chart value discovery.enabled=true grants the permission: %w", verb, name, err)
	}
	return fmt.Errorf("%s Source %s: %w", verb, name, err)
}

// finish writes the status and, after a failure, an event.
func (d *discoveryRun) finish(ctx context.Context, runErr error) error {
	now := metav1.NewTime(d.Now())
	cond := metav1.Condition{Type: v1alpha1.ConditionDiscovered, ObservedGeneration: d.kb.Generation, LastTransitionTime: now}
	var re *RunError
	if errors.As(runErr, &re) {
		cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, reason(re.Stage), re.Error()
		d.logger.ErrorContext(ctx, "discovery failed", "stage", re.Stage, "err", re.Msg)
		if d.Recorder != nil {
			d.Recorder.Eventf(d.kb, nil, corev1.EventTypeWarning, "DiscoveryFailed", "Discover", "%s",
				eventNote("discovery failed at "+re.Error()))
		}
	} else {
		cond.Status, cond.Reason, cond.Message = metav1.ConditionTrue, "DiscoverySucceeded", d.summary()
		d.status.LastDiscoveryTime = &now
		d.logger.InfoContext(ctx, "discovery succeeded", "matched", d.status.MatchingRepositories,
			"created", d.created, "deleted", d.deleted, "waiting", d.status.WaitingRepositories)
	}
	if runErr == nil && d.kb.Spec.Discovery == nil {
		d.status = v1alpha1.KnowledgeBaseStatus{}
	} else {
		apimeta.SetStatusCondition(&d.status.Conditions, cond)
	}
	on := d.status.OnboardingRepositories
	d.status.OnboardingRepositories = on[:min(len(on), maxListedRepos)]
	base := d.kb.DeepCopy()
	d.kb.Status = d.status
	return client.IgnoreNotFound(d.Client.Status().Patch(ctx, d.kb, client.MergeFrom(base)))
}

func (d *discoveryRun) summary() string {
	s := fmt.Sprintf("%d repos match, %d of them without a route, %d onboarding, %d waiting",
		d.status.MatchingRepositories, d.unrouted, len(d.status.OnboardingRepositories), d.status.WaitingRepositories)
	if n := len(d.taken); n > 0 {
		s += fmt.Sprintf("; %d without a Source because another object has its name: %s", n, strings.Join(d.taken[:min(n, maxListedRepos)], ", "))
	}
	return s
}

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	gogithub "github.com/google/go-github/v94/github"
	"go.opentelemetry.io/otel/codes"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
	"github.com/gjed/okf-operator/internal/propose"
)

const defaultRoute = "version: 1\ndefault:\n  bundle: repos\n  routes:\n    - page: repos/{repo}.md\n      type: Repository\n      paths: [README.md]\n"

func TestRepoMatches(t *testing.T) {
	both := &v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf", "docs"}, Properties: map[string]string{"kb": "infra", "tier": "1"}}
	topics := &v1alpha1.Discovery{Owner: "acme", Topics: both.Topics}
	props := &v1alpha1.Discovery{Owner: "acme", Properties: both.Properties}
	one := &v1alpha1.Discovery{Owner: "ACME", Properties: map[string]string{"kb": "infra"}}
	all := map[string]any{"kb": "infra", "tier": "1"}
	for name, tc := range map[string]struct {
		d    *v1alpha1.Discovery
		repo githubtest.InstallationRepo
		want bool
	}{
		"all topics":              {topics, githubtest.InstallationRepo{Topics: []string{"x", "docs", "okf"}}, true},
		"one topic missing":       {topics, githubtest.InstallationRepo{Topics: []string{"okf"}}, false},
		"all properties":          {props, githubtest.InstallationRepo{Properties: all}, true},
		"one property missing":    {props, githubtest.InstallationRepo{Properties: map[string]any{"kb": "infra"}}, false},
		"topics and properties":   {both, githubtest.InstallationRepo{Topics: both.Topics, Properties: all}, true},
		"topics only":             {both, githubtest.InstallationRepo{Topics: both.Topics}, false},
		"properties only":         {both, githubtest.InstallationRepo{Properties: all}, false},
		"multi-select":            {one, githubtest.InstallationRepo{Properties: map[string]any{"kb": []string{"web", "infra"}}}, true},
		"multi-select without it": {one, githubtest.InstallationRepo{Properties: map[string]any{"kb": []string{"web"}}}, false},
		"other value":             {one, githubtest.InstallationRepo{Properties: map[string]any{"kb": "web"}}, false},
		"value in another case":   {one, githubtest.InstallationRepo{Properties: map[string]any{"kb": "Infra"}}, false},
		"name in another case":    {one, githubtest.InstallationRepo{Properties: map[string]any{"KB": "infra"}}, false},
		"empty property":          {one, githubtest.InstallationRepo{Properties: map[string]any{"kb": ""}}, false},
		"null property":           {one, githubtest.InstallationRepo{Properties: map[string]any{"kb": nil}}, false},
		"no properties":           {one, githubtest.InstallationRepo{}, false},
		"archived":                {one, githubtest.InstallationRepo{Properties: all, Archived: true}, false},
		"disabled":                {one, githubtest.InstallationRepo{Properties: all, Disabled: true}, false},
		"knowledge repo":          {one, githubtest.InstallationRepo{FullName: "Acme/KB", Properties: all}, false},
		"another owner":           {one, githubtest.InstallationRepo{FullName: "other/web", Properties: all}, false},
	} {
		if tc.repo.FullName == "" {
			tc.repo.FullName = "acme/web"
		}
		b, _ := json.Marshal(tc.repo)
		r := &gogithub.Repository{}
		if err := json.Unmarshal(b, r); err != nil {
			t.Fatal(err)
		}
		if got := repoMatches(r, tc.d, "acme/kb"); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestSourceName(t *testing.T) {
	long := strings.Repeat("Long.Name_", 10)
	valid := regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	seen := map[string]string{}
	for _, in := range [][2]string{
		{"kb", "acme/a.b"}, {"kb", "acme/a-b"}, {"kb", "other/a-b"}, {"kb2", "acme/a-b"},
		{"kb", "acme/..."}, {"kb", "acme/.github"}, {long, "acme/" + long}, {long, "acme/" + long + "x"},
	} {
		name := sourceName(in[0], in[1])
		if len(name) > 63 || !valid.MatchString(name) {
			t.Errorf("%v: %q is not a valid name", in, name)
		}
		if prev, ok := seen[name]; ok {
			t.Errorf("%v and %s are both %q", in, prev, name)
		}
		seen[name] = fmt.Sprint(in)
	}
	if got := sourceName("kb", "acme/a.b"); !regexp.MustCompile(`^kb-a-b-[0-9a-f]{8}$`).MatchString(got) {
		t.Errorf("name = %q", got)
	}
	if sourceName("kb", "Acme/Web") != sourceName("kb", "acme/web") {
		t.Error("the name depends on the case of the repo")
	}
}

// discoveryFixture is a KnowledgeBase that discovers the topic okf in acme.
type discoveryFixture struct {
	t    *testing.T
	fake *githubtest.Fake
	r    *DiscoveryReconciler
	c    client.Client
	logs *syncBuffer
	pem  string
	now  time.Time
	// deletes are the options of every delete.
	deletes []client.DeleteOptions
	// fail, when set, answers creates and deletes of a Source.
	fail func(verb string) error
}

func discoverer(name string) *v1alpha1.KnowledgeBase {
	kb := knowledgeBase(name, "acme/"+name)
	kb.UID = types.UID(name + "-uid")
	kb.Spec.Discovery = &v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf"}}
	return kb
}

func newDiscovery(t *testing.T, objs ...client.Object) *discoveryFixture {
	t.Helper()
	f := &discoveryFixture{t: t, fake: githubtest.New(t), logs: &syncBuffer{}, now: time.Now().Truncate(time.Second)}
	_, f.pem = githubtest.WriteKey(t)
	for _, name := range []string{"kb", "kb2"} {
		f.fake.SetRepo("acme/"+name, "main", "")
		f.fake.SetFile("acme/"+name, "main", ".kb/routing.yaml", defaultRoute)
		objs = append(objs, secret(name+"-writer", map[string]string{v1alpha1.SecretKeyAppID: "7", v1alpha1.SecretKeyPrivateKey: f.pem}))
	}
	if !slices.ContainsFunc(objs, func(o client.Object) bool { _, ok := o.(*v1alpha1.KnowledgeBase); return ok }) {
		objs = append(objs, discoverer("kb"))
	}
	f.c = interceptor.NewClient(newClient(t, objs...).(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if f.fail != nil {
				return f.fail("create")
			}
			return c.Create(ctx, obj, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if f.fail != nil {
				return f.fail("delete")
			}
			var o client.DeleteOptions
			f.deletes = append(f.deletes, *o.ApplyOptions(opts))
			return c.Delete(ctx, obj, opts...)
		},
	})
	f.r = &DiscoveryReconciler{
		Client: f.c, Reader: f.c, Recorder: events.NewFakeRecorder(100), APIURL: f.fake.APIURL(),
		Logger: testLogger(f.logs), Now: func() time.Time { return f.now },
	}
	return f
}

// install makes repos of acme, all with the topic okf, the installation.
func (f *discoveryFixture) install(names ...string) {
	in := githubtest.Installation{Owner: "acme", PageSize: 2}
	for _, n := range names {
		in.Repos = append(in.Repos, githubtest.InstallationRepo{FullName: "acme/" + n, Topics: []string{"okf"}})
	}
	f.fake.SetInstallation(in)
}

func (f *discoveryFixture) runKB(name string) (time.Duration, v1alpha1.KnowledgeBaseStatus) {
	f.t.Helper()
	res, err := f.r.Reconcile(context.Background(), request(name))
	if err != nil {
		f.t.Fatal(err)
	}
	return res.RequeueAfter, f.kb(name).Status
}

func (f *discoveryFixture) run() (time.Duration, v1alpha1.KnowledgeBaseStatus) {
	f.t.Helper()
	return f.runKB("kb")
}

func (f *discoveryFixture) kb(name string) *v1alpha1.KnowledgeBase {
	f.t.Helper()
	kb := &v1alpha1.KnowledgeBase{}
	if err := f.c.Get(context.Background(), keyOf(name), kb); err != nil {
		f.t.Fatal(err)
	}
	return kb
}

func (f *discoveryFixture) editKB(edit func(*v1alpha1.KnowledgeBase)) {
	f.t.Helper()
	kb := f.kb("kb")
	edit(kb)
	if err := f.c.Update(context.Background(), kb); err != nil {
		f.t.Fatal(err)
	}
}

// sources are all Sources by name.
func (f *discoveryFixture) sources() map[string]v1alpha1.Source {
	f.t.Helper()
	list := &v1alpha1.SourceList{}
	if err := f.c.List(context.Background(), list); err != nil {
		f.t.Fatal(err)
	}
	out := map[string]v1alpha1.Source{}
	for _, s := range list.Items {
		out[s.Name] = s
	}
	return out
}

// want fails unless the repos of all Sources are these of acme.
func (f *discoveryFixture) want(names ...string) {
	f.t.Helper()
	var got []string
	for _, s := range f.sources() {
		got = append(got, strings.TrimPrefix(s.Spec.Repository, "acme/"))
	}
	slices.Sort(got)
	if !slices.Equal(got, names) {
		f.t.Fatalf("sources = %v, want %v\nlogs:\n%s", got, names, f.logs.String())
	}
}

// reconciled records the first successful reconcile of the created Source of
// acme/name.
func (f *discoveryFixture) reconciled(name string) {
	f.t.Helper()
	s := f.sources()[sourceName("kb", "acme/"+name)]
	s.Status.LastReconcileTime = new(metav1.NewTime(f.now))
	if err := f.c.Status().Update(context.Background(), &s); err != nil {
		f.t.Fatal(err)
	}
}

func (f *discoveryFixture) openPR(name string, fork bool) int {
	return f.fake.AddPullRequest("acme/kb", githubtest.PullRequest{Head: propose.Branch("acme/" + name), Base: "main", State: "open", Fork: fork})
}

func discovered(st v1alpha1.KnowledgeBaseStatus) metav1.Condition {
	if c := apimeta.FindStatusCondition(st.Conditions, v1alpha1.ConditionDiscovered); c != nil {
		return *c
	}
	return metav1.Condition{}
}

func TestDiscoveryCreatesSources(t *testing.T) {
	f := newDiscovery(t)
	f.install("Web", "api", "kb")
	spans.Reset()
	after, st := f.run()
	f.want("Web", "api")
	if after != DefaultDiscoveryInterval {
		t.Errorf("next run after %v, want the default interval", after)
	}
	if c := discovered(st); c.Status != metav1.ConditionTrue || st.MatchingRepositories != 2 || st.LastDiscoveryTime == nil ||
		!slices.Equal(st.OnboardingRepositories, []string{"acme/api", "acme/Web"}) || st.WaitingRepositories != 0 {
		t.Errorf("status = %+v", st)
	}
	s := f.sources()[sourceName("kb", "acme/web")]
	if len(s.OwnerReferences) != 1 {
		t.Fatalf("owner references = %+v", s.OwnerReferences)
	}
	o := s.OwnerReferences[0]
	if o.UID != "kb-uid" || o.Name != "kb" || o.Kind != "KnowledgeBase" || o.APIVersion != "okf.dev/v1alpha1" || o.Controller != nil || o.BlockOwnerDeletion != nil {
		t.Errorf("owner reference = %+v", o)
	}
	if s.Spec.KnowledgeBaseRef.Name != "kb" || s.Spec.RequeueInterval != nil || s.Spec.ReconcileInterval != nil {
		t.Errorf("spec = %+v, want the intervals left to the CRD", s.Spec)
	}
	if n := strings.Count(f.logs.String(), `"msg":"Source created"`); n != 2 {
		t.Errorf("%d log lines for 2 created Sources", n)
	}
	// No token can read the contents of a source repo.
	for _, req := range f.fake.TokenRequests() {
		if repos, ok := req.Body["repositories"]; ok && fmt.Sprint(repos) != "[kb]" {
			t.Errorf("token for %v", repos)
		}
	}
	attrs := map[string]string{}
	for _, sp := range spans.Ended() {
		if sp.Name() == "controller discovery" {
			for _, a := range sp.Attributes() {
				attrs[string(a.Key)] = a.Value.String()
			}
		}
	}
	if want := map[string]string{attrKB: "acme/kb", attrOutcome: "success", attrMatched: "2", attrCreated: "2", attrDeleted: "0", attrWaiting: "0"}; !maps.Equal(attrs, want) {
		t.Errorf("span attributes = %v, want %v", attrs, want)
	}

	// A second run changes nothing.
	before := f.sources()
	f.run()
	for name, s := range f.sources() {
		if s.ResourceVersion != before[name].ResourceVersion {
			t.Errorf("the second run changed %s", name)
		}
	}
	f.want("Web", "api")
	if w := f.fake.Writes(); slices.ContainsFunc(w, func(s string) bool { return !strings.HasSuffix(s, "/access_tokens") }) {
		t.Errorf("writes to GitHub: %v", w)
	}
}

func TestDiscoveryDeletesSources(t *testing.T) {
	for name, edit := range map[string]func(f *discoveryFixture){
		"left the installation": func(f *discoveryFixture) { f.install("web") },
		"topic removed": func(f *discoveryFixture) {
			f.fake.SetInstallation(githubtest.Installation{Owner: "acme", Repos: []githubtest.InstallationRepo{
				{FullName: "acme/web", Topics: []string{"okf"}}, {FullName: "acme/api"}}})
		},
		"archived": func(f *discoveryFixture) {
			f.fake.SetInstallation(githubtest.Installation{Owner: "acme", Repos: []githubtest.InstallationRepo{
				{FullName: "acme/web", Topics: []string{"okf"}}, {FullName: "acme/api", Topics: []string{"okf"}, Archived: true}}})
		},
		"no route any more": func(f *discoveryFixture) {
			f.fake.SetFile("acme/kb", "main", ".kb/routing.yaml", strings.Replace(runRouting, "acme/api", "acme/web", 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDiscovery(t, discoverer("kb"), newSource("hand", "acme/hand", "kb", time.Now()))
			f.install("api", "web")
			f.run()
			f.want("api", "hand", "web")
			f.openPR("api", false)
			edit(f)
			f.run()
			f.want("hand", "web")
			if len(f.deletes) != 1 || f.deletes[0].Preconditions == nil || f.deletes[0].Preconditions.UID == nil {
				t.Errorf("deletes = %+v, want one with the UID as a precondition", f.deletes)
			}
			if pr := f.fake.PullRequests("acme/kb")[0]; pr.State != "open" {
				t.Errorf("the open PR is %s", pr.State)
			}
			if !strings.Contains(f.logs.String(), `"msg":"Source deleted"`) {
				t.Error("no log line for the deleted Source")
			}
		})
	}
}

func TestDiscoveryHandWrittenSourceWins(t *testing.T) {
	// Another KnowledgeBase's Source for the same repo does not count.
	f := newDiscovery(t, discoverer("kb"), newSource("hand", "Acme/API", "kb", time.Now()), newSource("other", "acme/web", "kb9", time.Now()))
	f.install("api", "web")
	f.run()
	f.want("Acme/API", "web", "web")

	if err := f.c.Create(context.Background(), newSource("later", "acme/web", "kb", time.Now())); err != nil {
		t.Fatal(err)
	}
	f.run()
	if got := slices.Sorted(maps.Keys(f.sources())); !slices.Equal(got, []string{"hand", "later", "other"}) {
		t.Fatalf("sources = %v", got)
	}
}

// Removing the owner reference takes a created Source over.
func TestDiscoveryKeepsATakenOverSource(t *testing.T) {
	f := newDiscovery(t)
	f.install("api")
	f.run()
	s := f.sources()[sourceName("kb", "acme/api")]
	s.OwnerReferences = nil
	if err := f.c.Update(context.Background(), &s); err != nil {
		t.Fatal(err)
	}
	f.install()
	f.run()
	f.want("api")
}

// An edited created Source does not stand in for the one of its name.
func TestDiscoveryReplacesAnEditedSource(t *testing.T) {
	f := newDiscovery(t)
	f.install("api", "web")
	f.run()
	s := f.sources()[sourceName("kb", "acme/api")]
	s.Spec.Repository = "acme/web"
	if err := f.c.Update(context.Background(), &s); err != nil {
		t.Fatal(err)
	}
	f.run()
	f.want("api", "web")
}

func TestDiscoveryFailureChangesNothing(t *testing.T) {
	list := "/installation/repositories"
	repos := []githubtest.InstallationRepo{{FullName: "acme/new1", Topics: []string{"okf"}}, {FullName: "acme/new2", Topics: []string{"okf"}}, {FullName: "acme/new3", Topics: []string{"okf"}}}
	for name, tc := range map[string]struct {
		edit   func(f *discoveryFixture)
		reason string
	}{
		"first page": {func(f *discoveryFixture) { f.fake.FailStatus[list] = http.StatusBadGateway }, "ListingFailed"},
		"second page": {func(f *discoveryFixture) {
			f.fake.SetInstallation(githubtest.Installation{Owner: "acme", Repos: repos, PageSize: 2, FailPage: 2})
		}, "ListingFailed"},
		"total_count": {func(f *discoveryFixture) {
			f.fake.SetInstallation(githubtest.Installation{Owner: "acme", Repos: repos, TotalCount: new(4)})
		}, "ListingFailed"},
		"no installation": {func(f *discoveryFixture) { f.fake.SetInstallation(githubtest.Installation{}) }, "ListingFailed"},
		"routing map":     {func(f *discoveryFixture) { f.fake.SetFile("acme/kb", "main", ".kb/routing.yaml", "version: [") }, "RoutingFailed"},
		"no routing map":  {func(f *discoveryFixture) { f.fake.DeleteFile("acme/kb", "main", ".kb/routing.yaml") }, "RoutingFailed"},
		"open PRs":        {func(f *discoveryFixture) { f.fake.FailStatus["/repos/acme/kb/pulls"] = http.StatusBadGateway }, "PullsFailed"},
		"credentials": {func(f *discoveryFixture) {
			f.editKB(func(kb *v1alpha1.KnowledgeBase) { kb.Spec.Writer.AppSecretRef.Name = "missing" })
		}, "CredentialsFailed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDiscovery(t)
			f.install("api", "web")
			_, old := f.run()
			f.install("new1", "new2", "new3")
			tc.edit(f)
			f.now = f.now.Add(time.Hour)
			spans.Reset()
			after, st := f.run()
			f.want("api", "web")
			if c := discovered(st); c.Status != metav1.ConditionFalse || c.Reason != tc.reason || c.Message == "" {
				t.Errorf("condition = %+v, want reason %s", c, tc.reason)
			}
			if after != discoveryRetry {
				t.Errorf("next run after %v, want %v", after, discoveryRetry)
			}
			// The numbers stay those of the last complete run.
			if st.MatchingRepositories != 2 || !st.LastDiscoveryTime.Equal(old.LastDiscoveryTime) {
				t.Errorf("status = %+v", st)
			}
			if e := <-f.r.Recorder.(*events.FakeRecorder).Events; !strings.Contains(e, "DiscoveryFailed") {
				t.Errorf("event = %q", e)
			}
			if sp := spans.Ended(); len(sp) == 0 || sp[len(sp)-1].Status().Code != codes.Error {
				t.Error("the span has no error status")
			}
		})
	}
}

func TestDiscoveryForbidden(t *testing.T) {
	for _, verb := range []string{"create", "delete"} {
		f := newDiscovery(t)
		f.install("api")
		if verb == "delete" {
			f.run()
			f.install()
		}
		f.fail = func(got string) error {
			if got != verb {
				t.Errorf("%s, want %s", got, verb)
			}
			return apierrors.NewForbidden(schema.GroupResource{Group: "okf.dev", Resource: "sources"}, "x", errors.New("no access"))
		}
		after, st := f.run()
		c := discovered(st)
		if c.Status != metav1.ConditionFalse || !strings.Contains(c.Message, "discovery.enabled=true") || !strings.Contains(c.Message, verb) || after != discoveryRetry {
			t.Errorf("%s: condition = %+v, next run after %v", verb, c, after)
		}
	}
}

func TestDiscoveryReposWithoutARoute(t *testing.T) {
	f := newDiscovery(t)
	f.fake.SetFile("acme/kb", "main", ".kb/routing.yaml", runRouting)
	names := []string{"api"}
	for i := range 30 {
		names = append(names, fmt.Sprintf("r%02d", i))
	}
	f.install(names...)
	_, st := f.run()
	f.want("api")
	if st.MatchingRepositories != 31 || len(st.UnroutedRepositories) != maxListedRepos || st.UnroutedRepositories[0] != "acme/r00" {
		t.Errorf("status = %+v", st)
	}
	if c := discovered(st); !strings.Contains(c.Message, "30 of them without a route") {
		t.Errorf("message = %q", c.Message)
	}
}

func TestDiscoveryRemoved(t *testing.T) {
	f := newDiscovery(t, discoverer("kb"), newSource("hand", "acme/hand", "kb", time.Now()))
	f.install("api", "web")
	f.run()
	f.editKB(func(kb *v1alpha1.KnowledgeBase) { kb.Spec.Discovery = nil })
	requests := len(f.fake.Requests())
	after, st := f.run()
	f.want("hand")
	if after != 0 || len(st.Conditions) != 0 || st.LastDiscoveryTime != nil || st.MatchingRepositories != 0 || st.OnboardingRepositories != nil {
		t.Errorf("status = %+v, next run after %v", st, after)
	}
	version := f.kb("kb").ResourceVersion
	f.run()
	if f.kb("kb").ResourceVersion != version || len(f.fake.Requests()) != requests {
		t.Error("a KnowledgeBase without discovery caused a write or a GitHub request")
	}
}

func TestDiscoveryNeverUsed(t *testing.T) {
	kb := discoverer("kb")
	kb.Spec.Discovery = nil
	// Something else can set the same owner reference.
	f := newDiscovery(t, kb, newSource("hand", "acme/hand", "kb", time.Now()), created(newSource("owned", "acme/owned", "kb", time.Now()), kb))
	version := f.kb("kb").ResourceVersion
	if after, _ := f.run(); after != 0 {
		t.Errorf("next run after %v", after)
	}
	f.want("hand", "owned")
	if f.kb("kb").ResourceVersion != version || len(f.fake.Requests()) != 0 {
		t.Error("a KnowledgeBase without discovery caused a write or a GitHub request")
	}
}

func TestDiscoveryNameIsTaken(t *testing.T) {
	name := sourceName("kb", "acme/api")
	f := newDiscovery(t, discoverer("kb"), newSource(name, "acme/else", "kb", time.Now()))
	f.install("api", "web")
	_, st := f.run()
	f.want("else", "web")
	c := discovered(st)
	if c.Status != metav1.ConditionTrue || !strings.Contains(c.Message, "acme/api ("+name+")") || st.WaitingRepositories != 0 {
		t.Errorf("status = %+v", st)
	}
}

func TestDiscoveryOfTwoKnowledgeBases(t *testing.T) {
	f := newDiscovery(t, discoverer("kb"), discoverer("kb2"))
	f.install("api")
	for range 2 {
		f.runKB("kb")
		f.runKB("kb2")
	}
	got := f.sources()
	for _, kb := range []string{"kb", "kb2"} {
		if s := got[sourceName(kb, "acme/api")]; s.Spec.KnowledgeBaseRef.Name != kb || len(got) != 2 {
			t.Errorf("sources = %v", got)
		}
	}
	f.editKB(func(kb *v1alpha1.KnowledgeBase) { kb.Spec.Discovery = nil })
	f.run()
	if got := f.sources(); len(got) != 1 || got[sourceName("kb2", "acme/api")].Name == "" {
		t.Errorf("sources = %v, want the one of kb2", got)
	}
}

func TestDiscoveryInterval(t *testing.T) {
	f := newDiscovery(t)
	f.install("api")
	for _, tc := range []struct{ every, ok, failed time.Duration }{
		{2 * time.Hour, 2 * time.Hour, discoveryRetry}, {time.Minute, time.Minute, time.Minute}, {0, time.Hour, discoveryRetry},
	} {
		f.editKB(func(kb *v1alpha1.KnowledgeBase) {
			kb.Spec.Discovery.Interval = &metav1.Duration{Duration: tc.every}
		})
		delete(f.fake.FailStatus, "/installation/repositories")
		if got, _ := f.run(); got != tc.ok {
			t.Errorf("interval %v: next run after %v, want %v", tc.every, got, tc.ok)
		}
		f.fake.FailStatus["/installation/repositories"] = http.StatusBadGateway
		if got, _ := f.run(); got != tc.failed {
			t.Errorf("interval %v: next run after a failure after %v, want %v", tc.every, got, tc.failed)
		}
	}
}

func TestDiscoveryLimit(t *testing.T) {
	seven := []string{"a", "b", "c", "d", "e", "f", "g"}
	for name, tc := range map[string]struct {
		edit func(f *discoveryFixture)
		free bool
	}{
		"nothing happened": {func(*discoveryFixture) {}, false},
		"failing first reconcile": {func(f *discoveryFixture) {
			s := f.sources()[sourceName("kb", "acme/b")]
			s.Status.LastReconcileAttemptTime = new(metav1.NewTime(f.now))
			s.Status.Conditions = []metav1.Condition{{Type: v1alpha1.ConditionReconciled, Status: metav1.ConditionFalse, Reason: "WriteFailed"}}
			if err := f.c.Status().Update(context.Background(), &s); err != nil {
				f.t.Fatal(err)
			}
		}, false},
		"open first PR behind a page of others": {func(f *discoveryFixture) {
			for i := range 100 {
				f.openPR(fmt.Sprintf("x%d", i), false)
			}
			f.reconciled("b")
			f.openPR("b", false)
		}, false},
		"first reconcile without a PR":       {func(f *discoveryFixture) { f.reconciled("b") }, true},
		"open first PR":                      {func(f *discoveryFixture) { f.reconciled("b"); f.openPR("b", false) }, false},
		"open PR of the same name in a fork": {func(f *discoveryFixture) { f.reconciled("b"); f.openPR("b", true) }, true},
		// propose names the branch after the repo as the routing map spells it.
		"open first PR, spelled as in the routing map": {func(f *discoveryFixture) {
			f.fake.SetFile("acme/kb", "main", ".kb/routing.yaml", strings.Replace(runRouting, "acme/api", "Acme/B", 1)+strings.TrimPrefix(defaultRoute, "version: 1\n"))
			f.reconciled("b")
			f.fake.AddPullRequest("acme/kb", githubtest.PullRequest{Head: propose.Branch("Acme/B"), Base: "main", State: "open"})
		}, false},
		"merged first PR": {func(f *discoveryFixture) {
			f.reconciled("b")
			f.fake.SetPullState("acme/kb", f.openPR("b", false), "closed", "2027-01-01T00:00:00Z")
		}, true},
		"closed first PR": {func(f *discoveryFixture) {
			f.reconciled("b")
			f.fake.SetPullState("acme/kb", f.openPR("b", false), "closed", "")
		}, true},
		"onboarding repo no longer matches": {func(f *discoveryFixture) { f.install("a", "c", "d", "e", "f", "g") }, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDiscovery(t)
			f.install(seven...)
			after, st := f.run()
			f.want("a", "b", "c", "d", "e")
			if len(st.OnboardingRepositories) != maxOnboarding || st.WaitingRepositories != 2 || after != discoveryRetry {
				t.Fatalf("status = %+v, next run after %v", st, after)
			}
			tc.edit(f)
			_, st = f.run()
			_, ok := f.sources()[sourceName("kb", "acme/f")]
			if ok != tc.free || len(st.OnboardingRepositories) != maxOnboarding || slices.Contains(st.OnboardingRepositories, "acme/b") == tc.free {
				t.Errorf("f created: %v, want %v, status = %+v", ok, tc.free, st)
			}
		})
	}
}

// Once onboarded, a Source takes no place, whatever PRs it has, and the time
// is set once.
func TestDiscoveryLimitAfterOnboarding(t *testing.T) {
	f := newDiscovery(t)
	f.install("a")
	f.run()
	f.reconciled("a")
	f.run()
	at := f.sources()[sourceName("kb", "acme/a")].Status.OnboardedTime
	if at == nil || !at.Time.Equal(f.now) {
		t.Fatalf("onboardedTime = %v", at)
	}
	f.openPR("a", false)
	f.install("a", "b", "c", "d", "e", "f")
	f.now = f.now.Add(time.Hour)
	_, st := f.run()
	f.want("a", "b", "c", "d", "e", "f")
	if slices.Contains(st.OnboardingRepositories, "acme/a") || st.WaitingRepositories != 0 {
		t.Errorf("status = %+v", st)
	}
	if got := f.sources()[sourceName("kb", "acme/a")].Status.OnboardedTime; !got.Equal(at) {
		t.Errorf("onboardedTime = %v, want it unchanged", got)
	}
}

// The App key, its JWT and the installation token never reach status, events,
// logs or spans, even when GitHub echoes them back in an error.
func TestDiscoverySecretsNeverLeak(t *testing.T) {
	f := newDiscovery(t)
	f.install("api")
	f.fake.EchoAuth = true
	spans.Reset()
	var sinks strings.Builder
	for _, path := range []string{"/orgs/acme/installation", "/installation/repositories", "/repos/acme/kb/contents/.kb/routing.yaml", "/repos/acme/kb/pulls"} {
		f.fake.FailStatus = map[string]int{path: http.StatusBadGateway}
		_, st := f.run()
		if c := discovered(st); !strings.Contains(c.Message, "REDACTED") {
			t.Errorf("%s: message = %q, want a redacted echo", path, c.Message)
		}
		b, _ := json.Marshal(st)
		sinks.Write(b)
		sinks.WriteString(<-f.r.Recorder.(*events.FakeRecorder).Events)
	}
	for _, s := range spans.Ended() {
		fmt.Fprint(&sinks, s.Status().Description, s.Attributes(), s.Events())
	}
	sinks.WriteString(f.logs.String())
	secrets := []string{f.fake.InstallationToken, strings.Split(f.pem, "\n")[3]}
	for _, a := range f.fake.Auths() {
		secrets = append(secrets, strings.TrimPrefix(a, "Bearer "))
	}
	for _, s := range secrets {
		if strings.Contains(sinks.String(), s) {
			t.Errorf("%.12s... leaked", s)
		}
	}
}

func TestDiscoveryLogsHaveNoRepeatedKeys(t *testing.T) {
	f := newDiscovery(t)
	f.install("api")
	f.run()
	f.install()
	f.run()
	if got, err := repeatedKeys(f.logs.String()); err != nil || len(got) > 0 {
		t.Errorf("repeated keys %v, %v", got, err)
	}
}

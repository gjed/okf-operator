package controller

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/github/githubtest"
)

// TestDiscoveryAgainstAPIServer checks the CRD rules, then runs the manager
// against a real API server: a repo that gets the topic gets a Source and a
// first reconcile, and a listing that fails on its second page deletes nothing.
func TestDiscoveryAgainstAPIServer(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS is not set; run `make test` to fetch the envtest binaries")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join("..", "..", "deploy", "crds")}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.Stop() })
	scheme, err := Scheme()
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		d    v1alpha1.Discovery
		want string // "" means accepted
	}{
		"topic":            {v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf"}}, ""},
		"property":         {v1alpha1.Discovery{Owner: "acme", Properties: map[string]string{"kb": "Infra"}}, ""},
		"neither":          {v1alpha1.Discovery{Owner: "acme"}, "at least one topic or property"},
		"no owner":         {v1alpha1.Discovery{Topics: []string{"okf"}}, "owner"},
		"owner and name":   {v1alpha1.Discovery{Owner: "acme/web", Topics: []string{"okf"}}, "owner"},
		"upper case topic": {v1alpha1.Discovery{Owner: "acme", Topics: []string{"OKF"}}, "topics"},
		"repeated topic":   {v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf", "okf"}}, "Duplicate"},
		"a minute":         {v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf"}, Interval: &metav1.Duration{Duration: time.Minute}}, ""},
		"under a minute":   {v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf"}, Interval: &metav1.Duration{Duration: 59 * time.Second}}, "at least 1m"},
	} {
		kb := knowledgeBase("kb", "acme/kb")
		kb.GenerateName, kb.Name = "rule-", ""
		kb.Spec.Discovery = &tc.d
		err := c.Create(ctx, kb)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want == "" && kb.Spec.Discovery.Interval == nil:
			t.Errorf("%s: no default interval", name)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
		if err == nil {
			if err := c.Delete(ctx, kb); err != nil {
				t.Fatal(err)
			}
		}
	}

	gh := githubtest.New(t)
	gh.SetRepo("acme/kb", "main", "")
	gh.SetFile("acme/kb", "main", ".kb/routing.yaml", defaultRoute)
	web := githubtest.InstallationRepo{FullName: "acme/web"}
	gh.SetInstallation(githubtest.Installation{Owner: "acme", Repos: []githubtest.InstallationRepo{web}})
	_, pem := githubtest.WriteKey(t)
	if err := c.Create(ctx, secret("kb-writer", map[string]string{v1alpha1.SecretKeyAppID: "7", v1alpha1.SecretKeyPrivateKey: pem})); err != nil {
		t.Fatal(err)
	}
	p := &fakePipeline{}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{Config: cfg, WebhookAddr: "127.0.0.1:0", HealthAddr: "0", Pipeline: p,
			APIURL: gh.APIURL(), Logger: testLogger(&syncBuffer{}), sharedNames: true})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("manager: %v", err)
		}
	})

	kb := knowledgeBase("kb", "acme/kb")
	kb.Spec.Discovery = &v1alpha1.Discovery{Owner: "acme", Topics: []string{"okf"}}
	if err := c.Create(ctx, kb); err != nil {
		t.Fatal(err)
	}
	// wake changes the spec, which starts a run, and waits for its result.
	wake := func(every time.Duration, want metav1.ConditionStatus) *v1alpha1.KnowledgeBase {
		t.Helper()
		patch := client.MergeFrom(kb.DeepCopy())
		kb.Spec.Discovery.Interval = &metav1.Duration{Duration: every}
		if err := c.Patch(ctx, kb, patch); err != nil {
			t.Fatal(err)
		}
		got := &v1alpha1.KnowledgeBase{}
		for range 300 {
			if err := c.Get(ctx, client.ObjectKeyFromObject(kb), got); err != nil {
				t.Fatal(err)
			}
			if cond := discovered(got.Status); cond.Status == want && cond.ObservedGeneration == kb.Generation {
				return got
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("status = %+v, want Discovered %s for generation %d", got.Status, want, kb.Generation)
		return nil
	}
	list := func() []v1alpha1.Source {
		t.Helper()
		l := &v1alpha1.SourceList{}
		if err := c.List(ctx, l); err != nil {
			t.Fatal(err)
		}
		return l.Items
	}

	if st := wake(2*time.Hour, metav1.ConditionTrue).Status; st.MatchingRepositories != 0 || len(list()) != 0 {
		t.Fatalf("status = %+v, sources = %v", st, list())
	}

	web.Topics = []string{"okf"}
	gh.SetInstallation(githubtest.Installation{Owner: "acme", Repos: []githubtest.InstallationRepo{web}})
	if st := wake(3*time.Hour, metav1.ConditionTrue).Status; !slices.Equal(st.OnboardingRepositories, []string{"acme/web"}) {
		t.Fatalf("status = %+v", st)
	}
	got := list()
	if len(got) != 1 || len(got[0].OwnerReferences) != 1 || got[0].OwnerReferences[0].UID != kb.UID ||
		got[0].Spec.ReconcileInterval == nil || got[0].Spec.ReconcileInterval.Duration != DefaultReconcileInterval {
		t.Fatalf("sources = %+v", got)
	}
	for range 300 {
		if got = list(); got[0].Status.LastReconcileTime != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got[0].Status.LastReconcileTime == nil || p.modes()[0] != v1alpha1.ModeReconcile {
		t.Fatalf("runs = %v, status = %+v, want a reconcile first", p.modes(), got[0].Status)
	}

	// The second page would hold acme/web.
	other := githubtest.InstallationRepo{FullName: "acme/other", Topics: []string{"okf"}}
	in := githubtest.Installation{Owner: "acme", Repos: []githubtest.InstallationRepo{other, web}, PageSize: 1, FailPage: 2}
	gh.SetInstallation(in)
	wake(4*time.Hour, metav1.ConditionFalse)
	if now := list(); len(now) != 1 || now[0].UID != got[0].UID {
		t.Fatalf("sources = %+v after a failed listing, want the one from before", now)
	}

	// Complete again, without the topic on acme/web: the real API server takes
	// the delete with its precondition and the status patches.
	in.FailPage, in.Repos[1].Topics = 0, nil
	gh.SetInstallation(in)
	wake(5*time.Hour, metav1.ConditionTrue)
	if now := list(); len(now) != 1 || now[0].Spec.Repository != "acme/other" {
		t.Fatalf("sources = %+v, want acme/other only", now)
	}
	stale := types.UID("stale")
	if err := c.Delete(ctx, &list()[0], client.Preconditions{UID: &stale}); err == nil {
		t.Error("the API server ignored the UID precondition")
	}

	patch := client.MergeFrom(kb.DeepCopy())
	kb.Spec.Discovery = nil
	if err := c.Patch(ctx, kb, patch); err != nil {
		t.Fatal(err)
	}
	for range 300 {
		if err := c.Get(ctx, client.ObjectKeyFromObject(kb), kb); err != nil {
			t.Fatal(err)
		}
		if len(list()) == 0 && len(kb.Status.Conditions) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(list()) != 0 || len(kb.Status.Conditions) != 0 || kb.Status.LastDiscoveryTime != nil || kb.Status.MatchingRepositories != 0 {
		t.Errorf("sources = %v, status = %+v after discovery was removed", list(), kb.Status)
	}
}

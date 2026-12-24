package controller

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/gjed/okf-operator/api/v1alpha1"
	"github.com/gjed/okf-operator/internal/wif"
)

// TestFederationAgainstAPIServer checks against a real API server that the CRD
// refuses the federation blocks it must, and that the ServiceAccount token the
// exchange endpoint gets is the API server's, for the block's audience.
func TestFederationAgainstAPIServer(t *testing.T) {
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
	ctx := context.Background()
	if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}

	t.Run("CRD rules", func(t *testing.T) {
		for name, tc := range map[string]struct {
			baseURL, audience string
			key               bool
			want              string // "" means accepted
		}{
			"accepted":      {baseURL: "https://api.anthropic.com/v1"},
			"explicit port": {baseURL: "https://api.anthropic.com:443/v1"},
			"both":          {baseURL: "https://api.anthropic.com/v1", key: true, want: "mutually exclusive"},
			"suffixed host": {baseURL: "https://api.anthropic.com.example.org/v1", want: "must be on https://api.anthropic.com"},
			"userinfo host": {baseURL: "https://api.anthropic.com@example.org/v1", want: "must be on https://api.anthropic.com"},
			"plain HTTP":    {baseURL: "http://api.anthropic.com/v1", want: "must be on https://api.anthropic.com"},
			"other port":    {baseURL: "https://api.anthropic.com:8443/v1", want: "must be on https://api.anthropic.com"},
			"not a URL":     {baseURL: "api.anthropic.com", want: "must be on https://api.anthropic.com"},
		} {
			for _, role := range []string{"writer", "reviewer"} {
				kb := knowledgeBase("kb", "acme/kb")
				kb.GenerateName, kb.Name = "kb-", ""
				m := &kb.Spec.Writer.Model
				if role == "reviewer" {
					m = &kb.Spec.Reviewer.Model
				}
				federate(m, "fdrl_x")
				m.BaseURL = tc.baseURL
				if tc.key {
					m.APIKeySecretRef = &v1alpha1.SecretRef{Name: "key"}
				}
				err := c.Create(ctx, kb)
				switch {
				case tc.want == "" && err != nil:
					t.Errorf("%s %s: %v", role, name, err)
				case tc.want == "" && m.Federation.Audience != v1alpha1.DefaultAudience:
					t.Errorf("%s %s: audience = %q", role, name, m.Federation.Audience)
				case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
					t.Errorf("%s %s: err = %v, want %q", role, name, err, tc.want)
				}
			}
		}
		// The typed client omits an empty audience, so send one as YAML would.
		kb := knowledgeBase("empty-audience", "acme/kb")
		federate(&kb.Spec.Writer.Model, "fdrl_x")
		kb.Spec.Writer.Model.Federation.Audience = "x"
		if err := c.Create(ctx, kb); err != nil {
			t.Fatal(err)
		}
		patch := client.RawPatch(types.JSONPatchType, []byte(`[{"op":"replace","path":"/spec/writer/model/federation/audience","value":""}]`))
		if err := c.Patch(ctx, kb, patch); err == nil || !strings.Contains(err.Error(), "audience") {
			t.Errorf("empty audience: %v, want it rejected", err)
		}
	})

	t.Run("TokenRequest", func(t *testing.T) {
		sa := types.NamespacedName{Namespace: ns, Name: "okf-operator"}
		if err := c.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: sa.Namespace, Name: sa.Name}}); err != nil {
			t.Fatal(err)
		}
		type claims struct {
			Sub string   `json:"sub"`
			Aud []string `json:"aud"`
			Exp int64    `json:"exp"`
			Iat int64    `json:"iat"`
			ID  string   `json:"jti"`
		}
		var got []claims
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Assertion string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			var cl claims
			if parts := strings.Split(body.Assertion, "."); len(parts) == 3 {
				raw, _ := decodeSegment(parts[1])
				_ = json.Unmarshal(raw, &cl)
			}
			got = append(got, cl)
			_, _ = io.WriteString(w, `{"access_token":"access-token-123","expires_in":3600}`)
		}))
		t.Cleanup(srv.Close)
		cache := &wif.Cache{HTTP: &http.Client{Transport: toStub{srv.URL}}, Assertion: serviceAccountToken(c, sa)}
		for _, audience := range []string{"", "urn:other"} {
			block := v1alpha1.Federation{RuleID: "fdrl_x", OrganizationID: "org", Audience: audience}
			if _, err := cache.Token(ctx, block, func(string) {}); err != nil {
				t.Fatal(err)
			}
		}
		if len(got) != 2 {
			t.Fatalf("%d exchanges, want 2", len(got))
		}
		for i, want := range []string{v1alpha1.DefaultAudience, "urn:other"} {
			cl := got[i]
			if cl.Sub != "system:serviceaccount:team:okf-operator" || !slices.Equal(cl.Aud, []string{want}) || cl.Exp-cl.Iat != 3600 {
				t.Errorf("claims = %+v, want this ServiceAccount for %s for an hour", cl, want)
			}
		}
		if got[0].ID == "" || got[0].ID == got[1].ID {
			t.Errorf("jti %q and %q, want two different ones", got[0].ID, got[1].ID)
		}
	})
}

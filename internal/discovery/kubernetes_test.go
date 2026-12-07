package discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"deck/internal/config"
)

func TestKubernetesIngressTraefikAndGatewayDiscovery(t *testing.T) {
	k8sMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k8s-test-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/apis/networking.k8s.io/v1/ingresses":
			_, _ = w.Write([]byte(`{"items":[
				{
					"metadata":{"name":"grafana","namespace":"monitoring","annotations":{"deck.enable":"true","deck.name":"Grafana","deck.group":"Observability","deck.icon":"grafana"}},
					"spec":{"tls":[{"hosts":["grafana.k3s.lan"]}],"rules":[{"host":"grafana.k3s.lan"}]}
				},
				{
					"metadata":{"name":"ignored","namespace":"default","annotations":{}},
					"spec":{"rules":[{"host":"ignored.k3s.lan"}]}
				}
			]}`))
		case "/apis/traefik.io/v1alpha1/ingressroutes":
			_, _ = w.Write([]byte(`{"items":[
				{
					"metadata":{"name":"argocd","namespace":"ops","annotations":{"gethomepage.dev/enabled":"true","gethomepage.dev/name":"ArgoCD","gethomepage.dev/group":"GitOps"}},
					"spec":{"routes":[{"match":"Host(` + "`argo.k3s.lan`" + `)"}]}
				}
			]}`))
		case "/apis/gateway.networking.k8s.io/v1/httproutes":
			_, _ = w.Write([]byte(`{"items":[
				{
					"metadata":{"name":"immich","namespace":"media","annotations":{"deck.enable":"true","deck.name":"Immich","deck.group":"Media","deck.href":"javascript:alert(1)"}},
					"spec":{"hostnames":["photos.k3s.lan"]}
				},
				{
					"metadata":{"name":"jellyfin","namespace":"media","annotations":{"gethomepage.dev/enabled":"true","gethomepage.dev/name":"Jellyfin","gethomepage.dev/group":"Media"}},
					"spec":{"hostnames":["tv.k3s.lan"]}
				}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer k8sMock.Close()

	// Write a kubeconfig pointing to the mock server to verify kubeconfig parsing too.
	kcPath := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	kcYAML := `apiVersion: v1
kind: Config
current-context: homelab
contexts:
  - name: homelab
    context:
      cluster: c1
      user: u1
clusters:
  - name: c1
    cluster:
      server: ` + k8sMock.URL + `
users:
  - name: u1
    user:
      token: k8s-test-tok
`
	if err := os.WriteFile(kcPath, []byte(kcYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := &config.DeckConfig{
		Discovery: config.DiscoveryConfig{
			Kubernetes: []config.KubernetesSourceConfig{{Name: "k3s", Kubeconfig: kcPath}},
		},
	}
	groups, warn := DiscoverKubernetesGroups(context.Background(), cfg, nil)
	if warn != "" {
		t.Fatalf("unexpected k8s discovery warning: %s", warn)
	}
	if len(groups) != 3 {
		t.Fatalf("expected 3 groups (GitOps, Media, Observability), got %+v", groups)
	}
	byName := map[string]config.ItemConfig{}
	for _, g := range groups {
		for _, it := range g.Items {
			byName[it.Name] = it
		}
	}
	if byName["Grafana"].Href != "https://grafana.k3s.lan" || !byName["Grafana"].Discovered {
		t.Fatalf("unexpected Grafana ingress item: %+v", byName["Grafana"])
	}
	if byName["ArgoCD"].Href != "https://argo.k3s.lan" {
		t.Fatalf("unexpected ArgoCD IngressRoute item: %+v", byName["ArgoCD"])
	}
	if byName["Jellyfin"].Href != "https://tv.k3s.lan" {
		t.Fatalf("unexpected Jellyfin HTTPRoute item: %+v", byName["Jellyfin"])
	}
	if byName["Immich"].Href != "" {
		t.Fatalf("expected unsafe javascript: href stripped on Immich, got %q", byName["Immich"].Href)
	}
}

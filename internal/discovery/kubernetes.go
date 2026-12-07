package discovery

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v4"

	"deck/internal/config"
)

const (
	k8sServiceAccountTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	k8sServiceAccountCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

func k8sDiscoveryCacheKey(sources []config.KubernetesSourceConfig) string {
	var b strings.Builder
	b.WriteString("k8s:")
	for _, s := range sources {
		b.WriteString(s.Name)
		b.WriteByte('|')
		b.WriteString(s.APIServer)
		b.WriteByte('|')
		b.WriteString(s.Kubeconfig)
		b.WriteByte('|')
		b.WriteString(strings.Join(s.Namespaces, ","))
		b.WriteByte('|')
		b.WriteString(strconv.FormatBool(s.IncludeIngress == nil || *s.IncludeIngress))
		b.WriteString(strconv.FormatBool(s.IncludeTraefik == nil || *s.IncludeTraefik))
		b.WriteString(strconv.FormatBool(s.IncludeGateway == nil || *s.IncludeGateway))
		b.WriteByte(';')
	}
	return b.String()
}

// DiscoverKubernetesGroups discovers read-only services from Kubernetes Ingress,
// Traefik IngressRoute, and Gateway API HTTPRoute resources using deck.* and gethomepage.dev/* annotations.
// Results are cached (15s TTL + SWR + singleflight) and fetched in parallel with bounded timeout.
func DiscoverKubernetesGroups(ctx context.Context, cfg *config.DeckConfig, secrets *config.Secrets) ([]config.GroupConfig, string) {
	if cfg == nil || len(cfg.Discovery.Kubernetes) == 0 {
		return nil, ""
	}
	key := k8sDiscoveryCacheKey(cfg.Discovery.Kubernetes)
	sources := append([]config.KubernetesSourceConfig(nil), cfg.Discovery.Kubernetes...)
	return fetchGroupsCached(ctx, key, "kubernetes", 3*time.Second, func(bgCtx context.Context) ([]config.GroupConfig, string) {
		var mu sync.Mutex
		var errs []string
		grouped := map[string][]config.ItemConfig{}
		var groupOrder []string

		addItem := func(group string, it config.ItemConfig) {
			if it.Href != "" && !config.IsSafeHref(it.Href) {
				it.Href = ""
			}
			it.Discovered = true
			mu.Lock()
			if _, seen := grouped[group]; !seen {
				groupOrder = append(groupOrder, group)
			}
			grouped[group] = append(grouped[group], it)
			mu.Unlock()
		}
		addErr := func(msg string) {
			mu.Lock()
			errs = append(errs, msg)
			mu.Unlock()
		}

		for _, src := range sources {
			srcName := fallbackName(src.Name, "k8s")
			cli, baseURL, token, err := buildKubernetesClient(src, secrets)
			if err != nil {
				addErr(fmt.Sprintf("%s: %s", srcName, SanitizeDiscoveryError(err)))
				continue
			}
			namespaces := src.Namespaces
			if len(namespaces) == 0 {
				namespaces = []string{""} // cluster-wide list
			}
			incIngress := src.IncludeIngress == nil || *src.IncludeIngress
			incTraefik := src.IncludeTraefik == nil || *src.IncludeTraefik
			incGateway := src.IncludeGateway == nil || *src.IncludeGateway

			var wg sync.WaitGroup
			for _, ns := range namespaces {
				ns := ns
				if incIngress {
					wg.Add(1)
					go func() {
						defer wg.Done()
						ep := k8sListPath("/apis/networking.k8s.io/v1", ns, "ingresses")
						if items, err := fetchK8sIngresses(bgCtx, cli, baseURL+ep, token); err != nil {
							addErr(fmt.Sprintf("%s ingress: %s", srcName, SanitizeDiscoveryError(err)))
						} else {
							for _, svc := range items {
								addItem(svc.Group, svc.Item)
							}
						}
					}()
				}
				if incTraefik {
					wg.Add(1)
					go func() {
						defer wg.Done()
						ep := k8sListPath("/apis/traefik.io/v1alpha1", ns, "ingressroutes")
						if items, err := fetchK8sTraefikRoutes(bgCtx, cli, baseURL+ep, token); err != nil {
							addErr(fmt.Sprintf("%s ingressroute: %s", srcName, SanitizeDiscoveryError(err)))
						} else {
							for _, svc := range items {
								addItem(svc.Group, svc.Item)
							}
						}
					}()
				}
				if incGateway {
					wg.Add(1)
					go func() {
						defer wg.Done()
						ep := k8sListPath("/apis/gateway.networking.k8s.io/v1", ns, "httproutes")
						if items, err := fetchK8sHTTPRoutes(bgCtx, cli, baseURL+ep, token); err != nil {
							addErr(fmt.Sprintf("%s httproute: %s", srcName, SanitizeDiscoveryError(err)))
						} else {
							for _, svc := range items {
								addItem(svc.Group, svc.Item)
							}
						}
					}()
				}
			}
			wg.Wait()
		}

		sort.Strings(groupOrder)
		for _, g := range groupOrder {
			sort.SliceStable(grouped[g], func(i, j int) bool {
				return grouped[g][i].ID < grouped[g][j].ID
			})
		}
		sort.Strings(errs)
		out := make([]config.GroupConfig, 0, len(groupOrder))
		for _, g := range groupOrder {
			out = append(out, config.GroupConfig{Name: g, Items: grouped[g]})
		}
		return out, strings.Join(errs, "; ")
	})
}

func k8sListPath(apiBase, namespace, resource string) string {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return apiBase + "/" + resource
	}
	return fmt.Sprintf("%s/namespaces/%s/%s", apiBase, url.PathEscape(ns), resource)
}

func buildKubernetesClient(src config.KubernetesSourceConfig, secrets *config.Secrets) (*http.Client, string, string, error) {
	var (
		apiServer   string
		token       string
		caPEM       []byte
		clientCert  *tls.Certificate
		insecureTLS = src.InsecureTLS
	)

	switch {
	case strings.TrimSpace(src.APIServer) != "":
		resolvedServer, m1 := config.InterpolateString(src.APIServer, secrets, nil)
		resolvedTok, m2 := config.InterpolateString(src.Token, secrets, nil)
		if len(m1)+len(m2) > 0 {
			return nil, "", "", fmt.Errorf("missing secret/env: %s", strings.Join(append(m1, m2...), ", "))
		}
		apiServer = strings.TrimRight(strings.TrimSpace(resolvedServer), "/")
		token = strings.TrimSpace(resolvedTok)
		if strings.TrimSpace(src.CABundle) != "" {
			b, err := os.ReadFile(strings.TrimSpace(src.CABundle))
			if err != nil {
				return nil, "", "", err
			}
			caPEM = b
		}
	case strings.TrimSpace(src.Kubeconfig) != "":
		var err error
		apiServer, token, caPEM, clientCert, insecureTLS, err = parseKubeconfig(strings.TrimSpace(src.Kubeconfig), insecureTLS)
		if err != nil {
			return nil, "", "", err
		}
	default:
		// In-cluster ServiceAccount configuration.
		host := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST"))
		port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT"))
		if host == "" || port == "" {
			return nil, "", "", errors.New("kubernetes api_server, kubeconfig, or in-cluster environment is required")
		}
		apiServer = "https://" + net.JoinHostPort(host, port)
		tokBytes, err := os.ReadFile(k8sServiceAccountTokenPath)
		if err != nil {
			return nil, "", "", fmt.Errorf("read serviceaccount token: %w", err)
		}
		token = strings.TrimSpace(string(tokBytes))
		if b, err := os.ReadFile(k8sServiceAccountCAPath); err == nil {
			caPEM = b
		}
	}

	u, err := url.Parse(apiServer)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", "", errors.New("invalid kubernetes api_server url")
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecureTLS} //nolint:gosec // user opt-in for lab clusters
	if len(caPEM) > 0 {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(caPEM)
		tlsCfg.RootCAs = pool
	}
	if clientCert != nil {
		tlsCfg.Certificates = []tls.Certificate{*clientCert}
	}
	tr.TLSClientConfig = tlsCfg
	return &http.Client{Timeout: 3 * time.Second, Transport: tr}, apiServer, token, nil
}

func parseKubeconfig(path string, insecure bool) (string, string, []byte, *tls.Certificate, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", nil, nil, insecure, err
	}
	var kc struct {
		CurrentContext string `yaml:"current-context"`
		Contexts       []struct {
			Name    string `yaml:"name"`
			Context struct {
				Cluster string `yaml:"cluster"`
				User    string `yaml:"user"`
			} `yaml:"context"`
		} `yaml:"contexts"`
		Clusters []struct {
			Name    string `yaml:"name"`
			Cluster struct {
				Server                string `yaml:"server"`
				CertificateAuthority  string `yaml:"certificate-authority"`
				CertificateAuthData   string `yaml:"certificate-authority-data"`
				InsecureSkipTLSVerify bool   `yaml:"insecure-skip-tls-verify"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			Name string `yaml:"name"`
			User struct {
				Token                 string `yaml:"token"`
				ClientCertificateData string `yaml:"client-certificate-data"`
				ClientKeyData         string `yaml:"client-key-data"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(raw, &kc); err != nil {
		return "", "", nil, nil, insecure, fmt.Errorf("parse kubeconfig: %w", err)
	}
	var clusterName, userName string
	for _, c := range kc.Contexts {
		if c.Name == kc.CurrentContext || (kc.CurrentContext == "" && clusterName == "") {
			clusterName = c.Context.Cluster
			userName = c.Context.User
			if c.Name == kc.CurrentContext {
				break
			}
		}
	}
	var server string
	var caPEM []byte
	for _, cl := range kc.Clusters {
		if cl.Name == clusterName || clusterName == "" {
			server = strings.TrimRight(strings.TrimSpace(cl.Cluster.Server), "/")
			if cl.Cluster.InsecureSkipTLSVerify {
				insecure = true
			}
			if cl.Cluster.CertificateAuthData != "" {
				caPEM, _ = base64.StdEncoding.DecodeString(cl.Cluster.CertificateAuthData)
			} else if cl.Cluster.CertificateAuthority != "" {
				caPEM, _ = os.ReadFile(cl.Cluster.CertificateAuthority)
			}
			break
		}
	}
	var token string
	var cert *tls.Certificate
	for _, u := range kc.Users {
		if u.Name == userName || userName == "" {
			token = strings.TrimSpace(u.User.Token)
			if u.User.ClientCertificateData != "" && u.User.ClientKeyData != "" {
				certPEM, _ := base64.StdEncoding.DecodeString(u.User.ClientCertificateData)
				keyPEM, _ := base64.StdEncoding.DecodeString(u.User.ClientKeyData)
				if kp, err := tls.X509KeyPair(certPEM, keyPEM); err == nil {
					cert = &kp
				}
			}
			break
		}
	}
	if server == "" {
		return "", "", nil, nil, insecure, errors.New("kubeconfig contains no cluster server")
	}
	return server, token, caPEM, cert, insecure, nil
}

func k8sGET(ctx context.Context, cli *http.Client, target, token string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, http.StatusNotFound, nil // CRD not installed in cluster
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	return b, resp.StatusCode, err
}

func parseK8sAnnotations(kind, ns, name string, ann map[string]string, fallbackURL string) (DiscoveredService, bool) {
	if len(ann) == 0 {
		return DiscoveredService{}, false
	}
	enabled := strings.EqualFold(ann["deck.enable"], "true") ||
		strings.EqualFold(ann["gethomepage.dev/enabled"], "true")
	if !enabled {
		return DiscoveredService{}, false
	}
	title := firstNonEmpty(ann["deck.name"], ann["gethomepage.dev/name"], name)
	group := firstNonEmpty(ann["deck.group"], ann["gethomepage.dev/group"], "Kubernetes")
	href := firstNonEmpty(ann["deck.href"], ann["gethomepage.dev/href"], fallbackURL)
	icon := firstNonEmpty(ann["deck.icon"], ann["gethomepage.dev/icon"])
	desc := firstNonEmpty(ann["deck.description"], ann["gethomepage.dev/description"])
	id := fmt.Sprintf("k8s-%s-%s-%s", kind, ns, name)
	return DiscoveredService{
		Group: group,
		Item: config.ItemConfig{
			ID:          id,
			Name:        title,
			Href:        href,
			Icon:        icon,
			Description: desc,
			Discovered:  true,
		},
	}, true
}

func fetchK8sIngresses(ctx context.Context, cli *http.Client, target, token string) ([]DiscoveredService, error) {
	body, status, err := k8sGET(ctx, cli, target, token)
	if err != nil || status == http.StatusNotFound {
		return nil, err
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name        string            `json:"name"`
				Namespace   string            `json:"namespace"`
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				TLS   []any `json:"tls"`
				Rules []struct {
					Host string `json:"host"`
				} `json:"rules"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	var out []DiscoveredService
	for _, it := range list.Items {
		scheme := "http://"
		if len(it.Spec.TLS) > 0 {
			scheme = "https://"
		}
		var fallbackURL string
		for _, r := range it.Spec.Rules {
			if strings.TrimSpace(r.Host) != "" {
				fallbackURL = scheme + strings.TrimSpace(r.Host)
				break
			}
		}
		if svc, ok := parseK8sAnnotations("ing", it.Metadata.Namespace, it.Metadata.Name, it.Metadata.Annotations, fallbackURL); ok {
			out = append(out, svc)
		}
	}
	return out, nil
}

func fetchK8sTraefikRoutes(ctx context.Context, cli *http.Client, target, token string) ([]DiscoveredService, error) {
	body, status, err := k8sGET(ctx, cli, target, token)
	if err != nil || status == http.StatusNotFound {
		return nil, err
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name        string            `json:"name"`
				Namespace   string            `json:"namespace"`
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Routes []struct {
					Match string `json:"match"`
				} `json:"routes"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	var out []DiscoveredService
	for _, it := range list.Items {
		var fallbackURL string
		for _, r := range it.Spec.Routes {
			if idx := strings.Index(r.Match, "Host(`"); idx >= 0 {
				rest := r.Match[idx+len("Host(`"):]
				if end := strings.IndexByte(rest, '`'); end > 0 {
					fallbackURL = "https://" + rest[:end]
					break
				}
			}
		}
		if svc, ok := parseK8sAnnotations("traefik", it.Metadata.Namespace, it.Metadata.Name, it.Metadata.Annotations, fallbackURL); ok {
			out = append(out, svc)
		}
	}
	return out, nil
}

func fetchK8sHTTPRoutes(ctx context.Context, cli *http.Client, target, token string) ([]DiscoveredService, error) {
	body, status, err := k8sGET(ctx, cli, target, token)
	if err != nil || status == http.StatusNotFound {
		return nil, err
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name        string            `json:"name"`
				Namespace   string            `json:"namespace"`
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Hostnames []string `json:"hostnames"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	var out []DiscoveredService
	for _, it := range list.Items {
		var fallbackURL string
		for _, h := range it.Spec.Hostnames {
			if strings.TrimSpace(h) != "" {
				fallbackURL = "https://" + strings.TrimSpace(h)
				break
			}
		}
		if svc, ok := parseK8sAnnotations("gw", it.Metadata.Namespace, it.Metadata.Name, it.Metadata.Annotations, fallbackURL); ok {
			out = append(out, svc)
		}
	}
	return out, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

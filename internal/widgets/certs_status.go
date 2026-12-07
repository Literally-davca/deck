package widgets

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"deck/internal/config"
)

const (
	certStatusMaxTargets    = 12
	certStatusCertWorkers   = 4
	certStatusCertTimeout   = 5 * time.Second
	certStatusMatrixWorkers = 6
	certStatusMatrixTimeout = 4 * time.Second
)

// certStatusTestRootCAs is nil in production (uses system CAs) and may be set in unit tests.
var certStatusTestRootCAs *x509.CertPool

type certStatusCertInput struct {
	label       string
	hostname    string
	dialAddr    string
	displayHost string
}

type certStatusCertTarget struct {
	Label      string `json:"label"`
	Host       string `json:"host"`
	OK         bool   `json:"ok"`
	DaysLeft   int    `json:"days_left"`
	NotAfter   string `json:"not_after,omitempty"`
	Issuer     string `json:"issuer,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Unverified bool   `json:"unverified,omitempty"`
	Error      string `json:"error,omitempty"`
}

type certStatusCertPayload struct {
	Targets     []certStatusCertTarget `json:"targets"`
	WarnDays    int                    `json:"warn_days"`
	CritDays    int                    `json:"crit_days"`
	MaxItems    int                    `json:"max_items"`
	InsecureTLS bool                   `json:"insecure_tls,omitempty"`
	Total       int                    `json:"total"`
	OKCount     int                    `json:"ok_count"`
	CheckedAt   string                 `json:"checked_at"`
}

type certStatusMatrixInput struct {
	name string
	url  string
}

type certStatusMatrixTarget struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Up         bool   `json:"up"`
	StatusCode int    `json:"status_code"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

type certStatusMatrixPayload struct {
	Targets   []certStatusMatrixTarget `json:"targets"`
	UpCount   int                      `json:"up_count"`
	Total     int                      `json:"total"`
	MaxItems  int                      `json:"max_items"`
	CheckedAt string                   `json:"checked_at"`
}

func (s *Service) evalCertificateExpiry(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget not configured", FetchedAt: time.Now()}
	}
	targets, err := certStatusParseCertTargets(w)
	if err != nil {
		return CacheResult{Error: err.Error(), FetchedAt: time.Now()}
	}

	warnDays := optIntClamped(w.Options, "warn_days", 30, 1, 3650)
	critDays := optIntClamped(w.Options, "crit_days", 7, 0, 3650)
	maxItems := optIntClamped(w.Options, "max_items", 6, 0, 30)
	insecureTLS := optBool(w.Options, "insecure_tls", false)
	ttl := parseDurationOr(w.Refresh, 6*time.Hour)

	cacheKey := fmt.Sprintf("widget:%s:%s:certs", boardSlug, itemID)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		results := make([]certStatusCertTarget, len(targets))
		sem := make(chan struct{}, certStatusCertWorkers)
		var wg sync.WaitGroup

		for i, tgt := range targets {
			wg.Add(1)
			go func(idx int, t certStatusCertInput) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					results[idx] = certStatusCertTarget{
						Label: t.label,
						Host:  t.displayHost,
						OK:    false,
						Error: sanitizeProxyError(ctx.Err()).Error(),
					}
					return
				}
				results[idx] = certStatusProbeCert(ctx, t, insecureTLS)
			}(i, tgt)
		}
		wg.Wait()

		sort.SliceStable(results, func(i, j int) bool {
			a, b := results[i], results[j]
			aErr := a.Error != ""
			bErr := b.Error != ""
			if aErr != bErr {
				return aErr
			}
			if aErr && bErr {
				if a.Label != b.Label {
					return a.Label < b.Label
				}
				return a.Host < b.Host
			}
			if a.DaysLeft != b.DaysLeft {
				return a.DaysLeft < b.DaysLeft
			}
			if a.Label != b.Label {
				return a.Label < b.Label
			}
			return a.Host < b.Host
		})

		okCount := 0
		for _, r := range results {
			if r.OK {
				okCount++
			}
		}

		return certStatusCertPayload{
			Targets:     results,
			WarnDays:    warnDays,
			CritDays:    critDays,
			MaxItems:    maxItems,
			InsecureTLS: insecureTLS,
			Total:       len(results),
			OKCount:     okCount,
			CheckedAt:   time.Now().UTC().Format(time.RFC3339),
		}, nil
	})
}

func certStatusParseCertTargets(w *config.WidgetConfig) ([]certStatusCertInput, error) {
	type rawEntry struct {
		label string
		host  string
	}
	var rawEntries []rawEntry

	if w.Options != nil {
		if rawTargets, exists := w.Options["targets"]; exists && rawTargets != nil {
			switch list := rawTargets.(type) {
			case []any:
				if len(list) > certStatusMaxTargets {
					return nil, fmt.Errorf("certificate-expiry supports at most %d targets", certStatusMaxTargets)
				}
				for _, item := range list {
					switch v := item.(type) {
					case string:
						if strings.TrimSpace(v) != "" {
							rawEntries = append(rawEntries, rawEntry{host: strings.TrimSpace(v)})
						}
					case map[string]any:
						lbl := certStatusMapStr(v, "label", "name")
						hst := certStatusMapStr(v, "host", "url")
						if hst != "" || lbl != "" {
							rawEntries = append(rawEntries, rawEntry{label: lbl, host: hst})
						}
					case map[string]string:
						lbl := strings.TrimSpace(v["label"])
						if lbl == "" {
							lbl = strings.TrimSpace(v["name"])
						}
						hst := strings.TrimSpace(v["host"])
						if hst == "" {
							hst = strings.TrimSpace(v["url"])
						}
						if hst != "" || lbl != "" {
							rawEntries = append(rawEntries, rawEntry{label: lbl, host: hst})
						}
					}
				}
			case []string:
				if len(list) > certStatusMaxTargets {
					return nil, fmt.Errorf("certificate-expiry supports at most %d targets", certStatusMaxTargets)
				}
				for _, v := range list {
					if strings.TrimSpace(v) != "" {
						rawEntries = append(rawEntries, rawEntry{host: strings.TrimSpace(v)})
					}
				}
			case []map[string]any:
				if len(list) > certStatusMaxTargets {
					return nil, fmt.Errorf("certificate-expiry supports at most %d targets", certStatusMaxTargets)
				}
				for _, v := range list {
					lbl := certStatusMapStr(v, "label", "name")
					hst := certStatusMapStr(v, "host", "url")
					if hst != "" || lbl != "" {
						rawEntries = append(rawEntries, rawEntry{label: lbl, host: hst})
					}
				}
			case []map[string]string:
				if len(list) > certStatusMaxTargets {
					return nil, fmt.Errorf("certificate-expiry supports at most %d targets", certStatusMaxTargets)
				}
				for _, v := range list {
					lbl := strings.TrimSpace(v["label"])
					if lbl == "" {
						lbl = strings.TrimSpace(v["name"])
					}
					hst := strings.TrimSpace(v["host"])
					if hst == "" {
						hst = strings.TrimSpace(v["url"])
					}
					if hst != "" || lbl != "" {
						rawEntries = append(rawEntries, rawEntry{label: lbl, host: hst})
					}
				}
			}
		}
	}

	if len(rawEntries) == 0 && strings.TrimSpace(w.URL) != "" {
		rawEntries = append(rawEntries, rawEntry{host: strings.TrimSpace(w.URL)})
	}
	if len(rawEntries) == 0 {
		return nil, errors.New("at least one HTTPS target is required")
	}
	if len(rawEntries) > certStatusMaxTargets {
		return nil, fmt.Errorf("certificate-expiry supports at most %d targets", certStatusMaxTargets)
	}

	out := make([]certStatusCertInput, 0, len(rawEntries))
	for _, entry := range rawEntries {
		hostname, dialAddr, displayHost, err := certStatusNormalizeCertHost(entry.host)
		if err != nil {
			return nil, err
		}
		label := strings.TrimSpace(entry.label)
		if label == "" {
			label = displayHost
		}
		out = append(out, certStatusCertInput{
			label:       label,
			hostname:    hostname,
			dialAddr:    dialAddr,
			displayHost: displayHost,
		})
	}
	return out, nil
}

func certStatusNormalizeCertHost(raw string) (hostname, dialAddr, displayHost string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", "", errors.New("target host is required")
	}

	var host, port string
	if idx := strings.Index(s, "://"); idx != -1 {
		scheme := strings.ToLower(s[:idx])
		if scheme != "https" {
			return "", "", "", errors.New("only https:// targets are supported")
		}
		u, parseErr := url.Parse(s)
		if parseErr != nil || u.Hostname() == "" {
			return "", "", "", errors.New("invalid https target")
		}
		host = u.Hostname()
		port = u.Port()
	} else {
		if colon := strings.IndexByte(s, ':'); colon != -1 && !strings.HasPrefix(s, "[") && net.ParseIP(s) == nil {
			prefix := strings.ToLower(s[:colon])
			switch prefix {
			case "http", "file", "ftp", "tcp", "ws", "wss", "javascript", "data":
				return "", "", "", errors.New("only https:// targets are supported")
			}
		}
		if net.ParseIP(s) != nil {
			host = s
			port = "443"
		} else {
			u, parseErr := url.Parse("https://" + s)
			if parseErr != nil || u.Hostname() == "" {
				return "", "", "", errors.New("invalid https target")
			}
			host = u.Hostname()
			port = u.Port()
		}
	}

	if port == "" {
		port = "443"
	} else {
		pNum, convErr := strconv.Atoi(port)
		if convErr != nil || pNum < 1 || pNum > 65535 {
			return "", "", "", errors.New("invalid target port")
		}
	}

	dialAddr = net.JoinHostPort(host, port)
	displayHost = host
	if port != "443" {
		displayHost = dialAddr
	}
	return host, dialAddr, displayHost, nil
}

func certStatusProbeCert(ctx context.Context, tgt certStatusCertInput, insecureTLS bool) certStatusCertTarget {
	tCtx, cancel := context.WithTimeout(ctx, certStatusCertTimeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: certStatusCertTimeout}
	tlsDialer := &tls.Dialer{
		NetDialer: dialer,
		Config: &tls.Config{
			ServerName:         tgt.hostname,
			RootCAs:            certStatusTestRootCAs,
			InsecureSkipVerify: insecureTLS, //nolint:gosec // user opt-in per tile for self-signed homelab CAs
		},
	}

	conn, err := tlsDialer.DialContext(tCtx, "tcp", tgt.dialAddr)
	if err != nil {
		return certStatusCertTarget{
			Label: tgt.label,
			Host:  tgt.displayHost,
			OK:    false,
			Error: sanitizeProxyError(err).Error(),
		}
	}
	defer conn.Close()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return certStatusCertTarget{
			Label: tgt.label,
			Host:  tgt.displayHost,
			OK:    false,
			Error: "TLS handshake failed",
		}
	}

	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return certStatusCertTarget{
			Label: tgt.label,
			Host:  tgt.displayHost,
			OK:    false,
			Error: "no TLS certificate presented",
		}
	}

	leaf := state.PeerCertificates[0]
	until := time.Until(leaf.NotAfter)
	var daysLeft int
	if until <= 0 {
		daysLeft = int(math.Floor(until.Seconds() / 86400))
	} else {
		daysLeft = int(until.Seconds() / 86400)
	}

	issuer := strings.TrimSpace(leaf.Issuer.CommonName)
	if issuer == "" {
		issuer = strings.TrimSpace(leaf.Issuer.String())
	}
	subject := strings.TrimSpace(leaf.Subject.CommonName)
	if subject == "" && len(leaf.DNSNames) > 0 {
		subject = strings.TrimSpace(leaf.DNSNames[0])
	}
	if subject == "" {
		subject = strings.TrimSpace(leaf.Subject.String())
	}

	return certStatusCertTarget{
		Label:      tgt.label,
		Host:       tgt.displayHost,
		OK:         until > 0,
		DaysLeft:   daysLeft,
		NotAfter:   leaf.NotAfter.UTC().Format(time.RFC3339),
		Issuer:     issuer,
		Subject:    subject,
		Unverified: insecureTLS,
	}
}

func (s *Service) evalStatusMatrix(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "widget not configured", FetchedAt: time.Now()}
	}
	targets, err := certStatusParseMatrixTargets(w)
	if err != nil {
		return CacheResult{Error: err.Error(), FetchedAt: time.Now()}
	}

	insecureTLS := optBool(w.Options, "insecure_tls", false)
	accept4xx := optBool(w.Options, "accept_4xx", false)
	maxItems := optIntClamped(w.Options, "max_items", 12, 0, 30)
	ttl := parseDurationOr(w.Refresh, 30*time.Second)

	cacheKey := fmt.Sprintf("widget:%s:%s:statusmatrix", boardSlug, itemID)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		cli, closeIdle := certStatusMatrixHTTPClient(insecureTLS)
		defer closeIdle()

		results := make([]certStatusMatrixTarget, len(targets))
		sem := make(chan struct{}, certStatusMatrixWorkers)
		var wg sync.WaitGroup

		for i, tgt := range targets {
			wg.Add(1)
			go func(idx int, t certStatusMatrixInput) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					results[idx] = certStatusMatrixTarget{
						Name:  t.name,
						URL:   certStatusSanitizeDisplayURL(t.url),
						Up:    false,
						Error: sanitizeProxyError(ctx.Err()).Error(),
					}
					return
				}
				results[idx] = certStatusProbeMatrixTarget(ctx, cli, t, accept4xx)
			}(i, tgt)
		}
		wg.Wait()

		upCount := 0
		for _, r := range results {
			if r.Up {
				upCount++
			}
		}

		return certStatusMatrixPayload{
			Targets:   results,
			UpCount:   upCount,
			Total:     len(results),
			MaxItems:  maxItems,
			CheckedAt: time.Now().UTC().Format(time.RFC3339),
		}, nil
	})
}

func certStatusParseMatrixTargets(w *config.WidgetConfig) ([]certStatusMatrixInput, error) {
	var out []certStatusMatrixInput
	if w.Options == nil {
		return nil, errors.New("at least one target is required")
	}
	rawTargets, exists := w.Options["targets"]
	if !exists || rawTargets == nil {
		return nil, errors.New("at least one target is required")
	}

	add := func(name, rawURL string) {
		rawURL = strings.TrimSpace(rawURL)
		name = strings.TrimSpace(name)
		if rawURL == "" && name == "" {
			return
		}
		if name == "" {
			name = certStatusDefaultMatrixName(rawURL)
		}
		out = append(out, certStatusMatrixInput{name: name, url: rawURL})
	}

	switch list := rawTargets.(type) {
	case []any:
		if len(list) > certStatusMaxTargets {
			return nil, fmt.Errorf("status-matrix supports at most %d targets", certStatusMaxTargets)
		}
		for _, item := range list {
			switch v := item.(type) {
			case string:
				add("", v)
			case map[string]any:
				add(certStatusMapStr(v, "name", "label"), certStatusMapStr(v, "url", "host"))
			case map[string]string:
				n := strings.TrimSpace(v["name"])
				if n == "" {
					n = strings.TrimSpace(v["label"])
				}
				u := strings.TrimSpace(v["url"])
				if u == "" {
					u = strings.TrimSpace(v["host"])
				}
				add(n, u)
			}
		}
	case []string:
		if len(list) > certStatusMaxTargets {
			return nil, fmt.Errorf("status-matrix supports at most %d targets", certStatusMaxTargets)
		}
		for _, v := range list {
			add("", v)
		}
	case []map[string]any:
		if len(list) > certStatusMaxTargets {
			return nil, fmt.Errorf("status-matrix supports at most %d targets", certStatusMaxTargets)
		}
		for _, v := range list {
			add(certStatusMapStr(v, "name", "label"), certStatusMapStr(v, "url", "host"))
		}
	case []map[string]string:
		if len(list) > certStatusMaxTargets {
			return nil, fmt.Errorf("status-matrix supports at most %d targets", certStatusMaxTargets)
		}
		for _, v := range list {
			n := strings.TrimSpace(v["name"])
			if n == "" {
				n = strings.TrimSpace(v["label"])
			}
			u := strings.TrimSpace(v["url"])
			if u == "" {
				u = strings.TrimSpace(v["host"])
			}
			add(n, u)
		}
	}

	if len(out) == 0 {
		return nil, errors.New("at least one target is required")
	}
	if len(out) > certStatusMaxTargets {
		return nil, fmt.Errorf("status-matrix supports at most %d targets", certStatusMaxTargets)
	}
	return out, nil
}

func certStatusDefaultMatrixName(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil && u.Host != "" {
		return u.Host
	}
	return certStatusSanitizeDisplayURL(rawURL)
}

func certStatusSanitizeDisplayURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "tcp" {
		if scheme != "" {
			return scheme + "://"
		}
		return ""
	}
	clean := url.URL{
		Scheme: scheme,
		Host:   u.Host,
		Path:   u.Path,
	}
	return clean.String()
}

func certStatusMatrixHTTPClient(insecureTLS bool) (*http.Client, func()) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecureTLS {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // user opt-in per tile for self-signed homelab services
	} else if certStatusTestRootCAs != nil {
		tr.TLSClientConfig = &tls.Config{RootCAs: certStatusTestRootCAs}
	}
	cli := &http.Client{
		Timeout:   certStatusMatrixTimeout,
		Transport: tr,
	}
	return cli, tr.CloseIdleConnections
}

func certStatusProbeMatrixTarget(ctx context.Context, cli *http.Client, tgt certStatusMatrixInput, accept4xx bool) certStatusMatrixTarget {
	displayURL := certStatusSanitizeDisplayURL(tgt.url)
	u, err := url.Parse(strings.TrimSpace(tgt.url))
	if err != nil || u.Scheme == "" {
		return certStatusMatrixTarget{
			Name:  tgt.name,
			URL:   displayURL,
			Up:    false,
			Error: "invalid target URL",
		}
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
		if u.Host == "" {
			return certStatusMatrixTarget{
				Name:  tgt.name,
				URL:   displayURL,
				Up:    false,
				Error: "invalid target URL",
			}
		}
		tCtx, cancel := context.WithTimeout(ctx, certStatusMatrixTimeout)
		defer cancel()

		start := time.Now()
		req, reqErr := http.NewRequestWithContext(tCtx, http.MethodHead, u.String(), nil)
		if reqErr != nil {
			return certStatusMatrixTarget{
				Name:  tgt.name,
				URL:   displayURL,
				Up:    false,
				Error: "invalid target URL",
			}
		}
		resp, doErr := cli.Do(req)
		if doErr == nil && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			reqGet, getErr := http.NewRequestWithContext(tCtx, http.MethodGet, u.String(), nil)
			if getErr != nil {
				return certStatusMatrixTarget{
					Name:  tgt.name,
					URL:   displayURL,
					Up:    false,
					Error: "invalid target URL",
				}
			}
			resp, doErr = cli.Do(reqGet)
		}
		latencyMS := time.Since(start).Milliseconds()
		if doErr != nil {
			return certStatusMatrixTarget{
				Name:      tgt.name,
				URL:       displayURL,
				Up:        false,
				LatencyMS: latencyMS,
				Error:     sanitizeProxyError(doErr).Error(),
			}
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		status := resp.StatusCode
		up := (status >= 200 && status < 400) || (accept4xx && status >= 400 && status < 500)
		var errMsg string
		if !up {
			errMsg = fmt.Sprintf("HTTP %d", status)
		}
		return certStatusMatrixTarget{
			Name:       tgt.name,
			URL:        displayURL,
			Up:         up,
			StatusCode: status,
			LatencyMS:  latencyMS,
			Error:      errMsg,
		}

	case "tcp":
		host, port, splitErr := net.SplitHostPort(u.Host)
		if splitErr != nil || host == "" || port == "" {
			return certStatusMatrixTarget{
				Name:  tgt.name,
				URL:   displayURL,
				Up:    false,
				Error: "tcp target requires host:port",
			}
		}
		pNum, convErr := strconv.Atoi(port)
		if convErr != nil || pNum < 1 || pNum > 65535 {
			return certStatusMatrixTarget{
				Name:  tgt.name,
				URL:   displayURL,
				Up:    false,
				Error: "invalid tcp port",
			}
		}
		tCtx, cancel := context.WithTimeout(ctx, certStatusMatrixTimeout)
		defer cancel()

		start := time.Now()
		dialer := &net.Dialer{Timeout: certStatusMatrixTimeout}
		conn, dialErr := dialer.DialContext(tCtx, "tcp", net.JoinHostPort(host, port))
		latencyMS := time.Since(start).Milliseconds()
		if dialErr != nil {
			return certStatusMatrixTarget{
				Name:      tgt.name,
				URL:       displayURL,
				Up:        false,
				LatencyMS: latencyMS,
				Error:     sanitizeProxyError(dialErr).Error(),
			}
		}
		_ = conn.Close()
		return certStatusMatrixTarget{
			Name:       tgt.name,
			URL:        displayURL,
			Up:         true,
			StatusCode: 0,
			LatencyMS:  latencyMS,
		}

	default:
		return certStatusMatrixTarget{
			Name:  tgt.name,
			URL:   displayURL,
			Up:    false,
			Error: "unsupported URL scheme",
		}
	}
}

func certStatusMapStr(m map[string]any, primary, fallback string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[primary].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if fallback != "" {
		if v, ok := m[fallback].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

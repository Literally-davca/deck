package widgets

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deck/internal/config"
)

func testCertServer(t *testing.T, cn string, notBefore, notAfter time.Time) (*httptest.Server, *x509.Certificate) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatalf("serial: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   cn,
			Organization: []string{"Deck Test CA"},
		},
		Issuer: pkix.Name{
			CommonName: "Deck Test Issuer",
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{cn, "localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}

	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	ts.TLS = &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{der},
			PrivateKey:  priv,
		}},
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts, parsed
}

func testClosedTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestCertificateExpiryVerifiedAndUntrustedCA(t *testing.T) {
	now := time.Now()
	srvTrusted, certTrusted := testCertServer(t, "trusted.test", now.Add(-time.Hour), now.Add(45*24*time.Hour+time.Hour))
	srvUntrusted := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srvUntrusted.Close()

	// Configure test root CA pool to trust only srvTrusted.
	pool := x509.NewCertPool()
	pool.AddCert(certTrusted)
	prevPool := certStatusTestRootCAs
	certStatusTestRootCAs = pool
	t.Cleanup(func() { certStatusTestRootCAs = prevPool })

	svc := NewService(t.TempDir())
	// 1. Default insecure_tls=false: trusted succeeds (unverified=false), untrusted fails with TLS error.
	w := &config.WidgetConfig{
		Type: "certificate-expiry",
		Options: map[string]any{
			"targets": []any{
				map[string]any{"label": "Trusted", "host": srvTrusted.URL},
				map[string]any{"label": "Untrusted", "host": strings.TrimPrefix(srvUntrusted.URL, "https://")},
			},
			"warn_days": 30,
			"crit_days": 7,
		},
	}
	res := svc.evalCertificateExpiry(context.Background(), "main", "certs-1", w, true)
	if res.Error != "" {
		t.Fatalf("unexpected widget error: %s", res.Error)
	}
	payload, ok := res.Data.(certStatusCertPayload)
	if !ok {
		t.Fatalf("expected certStatusCertPayload, got %T", res.Data)
	}
	if payload.Total != 2 || payload.OKCount != 1 {
		t.Fatalf("expected total=2 ok_count=1, got total=%d ok=%d", payload.Total, payload.OKCount)
	}
	// Error entry must sort first.
	if payload.Targets[0].Label != "Untrusted" || payload.Targets[0].OK || payload.Targets[0].Error == "" {
		t.Fatalf("expected Untrusted first with error, got %+v", payload.Targets[0])
	}
	if strings.Contains(payload.Targets[0].Error, "127.0.0.1") {
		t.Fatalf("expected sanitized error without raw IP, got %q", payload.Targets[0].Error)
	}
	if payload.Targets[1].Label != "Trusted" || !payload.Targets[1].OK || payload.Targets[1].Unverified {
		t.Fatalf("expected Trusted verified ok, got %+v", payload.Targets[1])
	}
	if payload.Targets[1].DaysLeft < 44 || payload.Targets[1].DaysLeft > 46 {
		t.Fatalf("expected ~45 days_left, got %d", payload.Targets[1].DaysLeft)
	}
	if payload.Targets[1].Subject == "" || payload.Targets[1].Issuer == "" || payload.Targets[1].NotAfter == "" {
		t.Fatalf("expected cert metadata populated, got %+v", payload.Targets[1])
	}

	// 2. Opt-in insecure_tls=true: untrusted CA succeeds with unverified=true.
	wInsecure := &config.WidgetConfig{
		Type: "certificate-expiry",
		Options: map[string]any{
			"insecure_tls": true,
			"targets": []any{
				map[string]any{"label": "Untrusted", "host": srvUntrusted.URL},
			},
		},
	}
	resInsec := svc.evalCertificateExpiry(context.Background(), "main", "certs-2", wInsecure, true)
	if resInsec.Error != "" {
		t.Fatalf("unexpected error with insecure_tls: %s", resInsec.Error)
	}
	pInsec := resInsec.Data.(certStatusCertPayload)
	if len(pInsec.Targets) != 1 || !pInsec.Targets[0].OK || !pInsec.Targets[0].Unverified {
		t.Fatalf("expected target ok=true and unverified=true, got %+v", pInsec.Targets)
	}
}

func TestCertificateExpirySortingAndPartialFailure(t *testing.T) {
	now := time.Now()
	srvExpired, _ := testCertServer(t, "expired.test", now.Add(-10*24*time.Hour), now.Add(-5*24*time.Hour))
	srvCrit, _ := testCertServer(t, "crit.test", now.Add(-time.Hour), now.Add(4*24*time.Hour+time.Hour))
	srvWarn, _ := testCertServer(t, "warn.test", now.Add(-time.Hour), now.Add(20*24*time.Hour+time.Hour))
	srvHealthy, _ := testCertServer(t, "healthy.test", now.Add(-time.Hour), now.Add(90*24*time.Hour+time.Hour))
	closedAddr := testClosedTCPAddr(t)

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{
		Type: "certificate-expiry",
		Options: map[string]any{
			"insecure_tls": true,
			"warn_days":    30,
			"crit_days":    7,
			"targets": []any{
				map[string]any{"label": "Healthy", "host": srvHealthy.URL + "/some/path"},
				map[string]any{"label": "Warn", "host": strings.TrimPrefix(srvWarn.URL, "https://")},
				map[string]any{"label": "Closed", "host": closedAddr},
				map[string]any{"label": "Expired", "host": srvExpired.URL},
				map[string]any{"label": "Crit", "host": srvCrit.URL},
			},
		},
	}

	res := svc.evalCertificateExpiry(context.Background(), "main", "certs-sort", w, true)
	if res.Error != "" {
		t.Fatalf("unexpected widget error: %s", res.Error)
	}
	p := res.Data.(certStatusCertPayload)
	if len(p.Targets) != 5 {
		t.Fatalf("expected 5 targets, got %d", len(p.Targets))
	}

	// Expected order: Closed (dial error), Expired (days_left <= 0), Crit (~4d), Warn (~20d), Healthy (~90d).
	wantLabels := []string{"Closed", "Expired", "Crit", "Warn", "Healthy"}
	for i, want := range wantLabels {
		if p.Targets[i].Label != want {
			t.Fatalf("index %d: want %s, got %s (all: %+v)", i, want, p.Targets[i].Label, p.Targets)
		}
	}
	if p.Targets[0].OK || p.Targets[0].Error == "" || strings.Contains(p.Targets[0].Error, "127.0.0.1") {
		t.Fatalf("expected Closed sanitized dial error, got %+v", p.Targets[0])
	}
	if p.Targets[1].OK || p.Targets[1].DaysLeft >= 0 {
		t.Fatalf("expected Expired ok=false and days_left<0, got %+v", p.Targets[1])
	}
	if !p.Targets[2].OK || p.Targets[2].DaysLeft != 4 {
		t.Fatalf("expected Crit ok=true days_left=4, got %+v", p.Targets[2])
	}
	if !p.Targets[3].OK || p.Targets[3].DaysLeft != 20 {
		t.Fatalf("expected Warn ok=true days_left=20, got %+v", p.Targets[3])
	}
	if !p.Targets[4].OK || p.Targets[4].DaysLeft != 90 {
		t.Fatalf("expected Healthy ok=true days_left=90, got %+v", p.Targets[4])
	}
	if p.OKCount != 3 {
		t.Fatalf("expected ok_count=3, got %d", p.OKCount)
	}

	// Verify JSON serialization contains expected keys for health.ts / WidgetCard.svelte.
	rawJSON, err := json.Marshal(res.Data)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for _, k := range []string{"targets", "warn_days", "crit_days", "checked_at"} {
		if _, exists := decoded[k]; !exists {
			t.Fatalf("missing JSON key %q in %s", k, string(rawJSON))
		}
	}
}

func TestCertificateExpiryValidationAndURLFallback(t *testing.T) {
	svc := NewService(t.TempDir())

	// Empty targets and empty URL -> setup error.
	resEmpty := svc.evalCertificateExpiry(context.Background(), "main", "empty", &config.WidgetConfig{
		Type: "certificate-expiry",
	}, true)
	if resEmpty.Error == "" {
		t.Fatal("expected setup error for empty certificate-expiry targets")
	}

	// >12 targets -> validation error.
	tooMany := make([]string, 13)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("host%d.example.com", i)
	}
	resMany := svc.evalCertificateExpiry(context.Background(), "main", "many", &config.WidgetConfig{
		Type:    "certificate-expiry",
		Options: map[string]any{"targets": tooMany},
	}, true)
	if resMany.Error == "" {
		t.Fatal("expected validation error for >12 certificate-expiry targets")
	}

	// Non-HTTPS schemes rejected.
	for _, bad := range []string{"http://example.com", "file:///etc/passwd", "tcp://example.com:443", "ftp://example.com"} {
		resBad := svc.evalCertificateExpiry(context.Background(), "main", "bad-"+bad, &config.WidgetConfig{
			Type:    "certificate-expiry",
			Options: map[string]any{"targets": []string{bad}},
		}, true)
		if resBad.Error == "" {
			t.Fatalf("expected non-HTTPS target %q to be rejected", bad)
		}
	}

	// Fallback to w.URL when options.targets is omitted.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	resFallback := svc.evalCertificateExpiry(context.Background(), "main", "fallback", &config.WidgetConfig{
		Type:    "certificate-expiry",
		URL:     srv.URL,
		Options: map[string]any{"insecure_tls": true},
	}, true)
	if resFallback.Error != "" {
		t.Fatalf("unexpected fallback error: %s", resFallback.Error)
	}
	p := resFallback.Data.(certStatusCertPayload)
	if len(p.Targets) != 1 || !p.Targets[0].OK {
		t.Fatalf("expected single fallback target ok, got %+v", p.Targets)
	}

	// Caching check: second non-forced call uses cache without redialing.
	srv.Close()
	resCached := svc.evalCertificateExpiry(context.Background(), "main", "fallback", &config.WidgetConfig{
		Type:    "certificate-expiry",
		URL:     srv.URL,
		Options: map[string]any{"insecure_tls": true},
	}, false)
	if resCached.Error != "" {
		t.Fatalf("expected cached response after server closed, got %s", resCached.Error)
	}
}

func TestStatusMatrixHTTPAndTCPAndFallback(t *testing.T) {
	var headCalls atomic.Int32
	var getCalls atomic.Int32

	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			headCalls.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srvOK.Close()

	// 405 on HEAD triggers GET fallback -> 200 OK.
	srvHeadFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		getCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srvHeadFallback.Close()

	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv401.Close()

	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv500.Close()

	srvTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srvTLS.Close()

	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcp listen: %v", err)
	}
	defer tcpLn.Close()
	go func() {
		for {
			c, aErr := tcpLn.Accept()
			if aErr != nil {
				return
			}
			_ = c.Close()
		}
	}()
	closedTCP := testClosedTCPAddr(t)

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{
		Type: "status-matrix",
		Options: map[string]any{
			"insecure_tls": true,
			"accept_4xx":   false,
			"targets": []any{
				map[string]any{"name": "Web OK", "url": srvOK.URL + "/health?secret=abc"},
				map[string]any{"name": "GET Fallback", "url": srvHeadFallback.URL},
				map[string]any{"name": "Auth 401", "url": srv401.URL},
				map[string]any{"name": "Broken 500", "url": srv500.URL},
				map[string]any{"name": "SelfSigned HTTPS", "url": srvTLS.URL},
				map[string]any{"name": "TCP Up", "url": "tcp://" + tcpLn.Addr().String()},
				map[string]any{"name": "TCP Down", "url": "tcp://" + closedTCP},
				map[string]any{"name": "File Scheme", "url": "file:///etc/passwd"},
			},
		},
	}

	res := svc.evalStatusMatrix(context.Background(), "main", "sm-1", w, true)
	if res.Error != "" {
		t.Fatalf("unexpected widget error: %s", res.Error)
	}
	p, ok := res.Data.(certStatusMatrixPayload)
	if !ok {
		t.Fatalf("expected certStatusMatrixPayload, got %T", res.Data)
	}
	if p.Total != 8 || p.UpCount != 4 {
		t.Fatalf("expected total=8 up_count=4, got total=%d up_count=%d (targets: %+v)", p.Total, p.UpCount, p.Targets)
	}
	if headCalls.Load() < 1 || getCalls.Load() != 1 {
		t.Fatalf("expected HEAD and 405->GET fallback, head=%d get=%d", headCalls.Load(), getCalls.Load())
	}

	// Query params must be stripped from returned URL.
	if strings.Contains(p.Targets[0].URL, "secret=abc") {
		t.Fatalf("expected query string stripped from URL, got %q", p.Targets[0].URL)
	}
	// 401 is down when accept_4xx=false.
	if p.Targets[2].Up || p.Targets[2].StatusCode != 401 {
		t.Fatalf("expected 401 down, got %+v", p.Targets[2])
	}
	// 500 is down.
	if p.Targets[3].Up || p.Targets[3].StatusCode != 500 {
		t.Fatalf("expected 500 down, got %+v", p.Targets[3])
	}
	// Self-signed HTTPS is up with insecure_tls=true.
	if !p.Targets[4].Up || p.Targets[4].StatusCode != 200 {
		t.Fatalf("expected SelfSigned HTTPS up, got %+v", p.Targets[4])
	}
	// TCP Up.
	if !p.Targets[5].Up || p.Targets[5].StatusCode != 0 {
		t.Fatalf("expected TCP Up, got %+v", p.Targets[5])
	}
	// TCP Down sanitized without raw IP.
	if p.Targets[6].Up || p.Targets[6].Error == "" || strings.Contains(p.Targets[6].Error, "127.0.0.1") {
		t.Fatalf("expected sanitized TCP Down error, got %+v", p.Targets[6])
	}
	// file:// rejected cleanly per target without leaking /etc/passwd.
	if p.Targets[7].Up || p.Targets[7].Error == "" || strings.Contains(p.Targets[7].Error, "/etc/passwd") || strings.Contains(p.Targets[7].URL, "/etc/passwd") {
		t.Fatalf("expected sanitized file:// rejection, got %+v", p.Targets[7])
	}

	// accept_4xx=true treats 401 as up, and insecure_tls=false rejects self-signed HTTPS.
	wAccept4xx := &config.WidgetConfig{
		Type: "status-matrix",
		Options: map[string]any{
			"accept_4xx":   true,
			"insecure_tls": false,
			"targets": []any{
				map[string]any{"name": "Auth 401", "url": srv401.URL},
				map[string]any{"name": "SelfSigned HTTPS", "url": srvTLS.URL},
			},
		},
	}
	res4xx := svc.evalStatusMatrix(context.Background(), "main", "sm-4xx", wAccept4xx, true)
	p4xx := res4xx.Data.(certStatusMatrixPayload)
	if !p4xx.Targets[0].Up || p4xx.Targets[0].StatusCode != 401 {
		t.Fatalf("expected 401 up with accept_4xx=true, got %+v", p4xx.Targets[0])
	}
	if p4xx.Targets[1].Up || p4xx.Targets[1].Error == "" {
		t.Fatalf("expected SelfSigned HTTPS rejected when insecure_tls=false, got %+v", p4xx.Targets[1])
	}
}

func TestStatusMatrixValidationAndTimeout(t *testing.T) {
	svc := NewService(t.TempDir())

	// Empty -> setup error.
	resEmpty := svc.evalStatusMatrix(context.Background(), "main", "sm-empty", &config.WidgetConfig{
		Type: "status-matrix",
	}, true)
	if resEmpty.Error == "" {
		t.Fatal("expected setup error for empty status-matrix targets")
	}

	// >12 -> validation error.
	tooMany := make([]string, 13)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("https://example%d.com", i)
	}
	resMany := svc.evalStatusMatrix(context.Background(), "main", "sm-many", &config.WidgetConfig{
		Type:    "status-matrix",
		Options: map[string]any{"targets": tooMany},
	}, true)
	if resMany.Error == "" {
		t.Fatal("expected validation error for >12 status-matrix targets")
	}

	// Slow endpoint does not block fast endpoint and times out cleanly when ctx expires.
	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fastSrv.Close()

	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	resTimeout := svc.evalStatusMatrix(ctx, "main", "sm-timeout", &config.WidgetConfig{
		Type: "status-matrix",
		Options: map[string]any{
			"targets": []string{fastSrv.URL, slowSrv.URL},
		},
	}, true)
	if resTimeout.Error != "" {
		t.Fatalf("expected partial result instead of top-level error, got %s", resTimeout.Error)
	}
	p := resTimeout.Data.(certStatusMatrixPayload)
	if len(p.Targets) != 2 || !p.Targets[0].Up || p.Targets[1].Up || p.Targets[1].Error == "" {
		t.Fatalf("expected fast up and slow timed out, got %+v", p.Targets)
	}
}

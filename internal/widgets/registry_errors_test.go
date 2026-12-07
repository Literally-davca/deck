package widgets

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCertificateErrorsHideNames(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()

	_, untrusted := http.Get(srv.URL)
	cli := srv.Client()
	cli.Transport.(*http.Transport).TLSClientConfig.ServerName = "secret-nas.example.org"
	_, wrongName := cli.Get(srv.URL)
	for _, err := range []error{untrusted, wrongName} {
		if err == nil {
			t.Fatal("expected a TLS error")
		}
		got := sanitizeProxyError(err).Error()
		if !strings.Contains(got, "certificate") || strings.Contains(got, "example") || strings.Contains(got, "127.0.0.1") {
			t.Fatalf("%q from %q", got, err)
		}
	}
}

func TestEnergyCacheEndsWithTheQuarterHour(t *testing.T) {
	at := time.Date(2026, 12, 7, 10, 14, 0, 0, time.UTC)
	if got := energyCacheTTL(30*time.Minute, at); got != 61*time.Second {
		t.Fatalf("ttl %v", got)
	}
	if got := energyCacheTTL(10*time.Second, at); got != 10*time.Second {
		t.Fatalf("short refresh must win, got %v", got)
	}
}

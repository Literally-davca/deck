package importer

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestHomepageImportSecretsVarsAndFallback(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f1, _ := zw.Create("services.yaml")
	_, _ = f1.Write([]byte(`
- Media:
    - Jellyfin:
        href: https://{{HOMEPAGE_VAR_DOMAIN}}
        icon: jellyfin.svg
        widget:
          type: jellyfin
          url: http://jellyfin:8096
          key: plain-jelly-key
    - CustomApp:
        href: https://custom.lan
        widget:
          type: exotic-unsupported-widget
`))
	f2, _ := zw.Create("custom.css")
	_, _ = f2.Write([]byte("body { color: #fff; }\n"))
	_ = zw.Close()

	res, err := ParseUpload("homepage", "homepage.zip", buf.Bytes())
	if err != nil {
		t.Fatalf("ParseUpload: %v", err)
	}
	if res.Report.ImportedItems != 2 {
		t.Fatalf("expected 2 items, got %d", res.Report.ImportedItems)
	}
	if res.Secrets["media_jellyfin_api_key"] != "plain-jelly-key" {
		t.Fatalf("expected secret extracted, got %+v", res.Secrets)
	}
	if !strings.Contains(res.Report.PreviewYAML, "${DOMAIN}") {
		t.Fatalf("expected HOMEPAGE_VAR converted to ${DOMAIN}, got:\n%s", res.Report.PreviewYAML)
	}
	if len(res.Report.Unsupported) != 1 || !strings.Contains(res.Report.Unsupported[0], "exotic-unsupported-widget") {
		t.Fatalf("expected unsupported widget recorded, got %v", res.Report.Unsupported)
	}
}

func TestZipSlipTraversalRejected(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("../../evil.yaml")
	_, _ = f.Write([]byte("x: 1"))
	_ = zw.Close()

	if _, err := ParseUpload("auto", "evil.zip", buf.Bytes()); err == nil {
		t.Fatal("expected zip-slip traversal rejected")
	}
}

func TestHomarrV0GlanceAndDashy(t *testing.T) {
	homarrJSON := []byte(`{
		"configProperties":{"name":"Lab"},
		"categories":[{"id":"c1","name":"Infra"}],
		"apps":[{"id":"a1","name":"Proxmox","url":"https://pve.lan","area":{"type":"category","properties":{"id":"c1"}},"shape":{"lg":{"size":{"width":4,"height":2}}}}],
		"widgets":[{"id":"w1","type":"weather"}]
	}`)
	hr, err := ParseUpload("homarr", "default.json", homarrJSON)
	if err != nil || hr.Report.ImportedItems != 1 {
		t.Fatalf("homarr import failed: err=%v rep=%+v", err, hr)
	}

	glanceYML := []byte(`
pages:
  - name: Home
    columns:
      - widgets:
          - type: bookmarks
            groups:
              - title: Dev
                links:
                  - title: Gitea
                    url: https://git.lan
          - type: server-stats
`)
	gr, err := ParseUpload("glance", "glance.yml", glanceYML)
	if err != nil || gr.Report.ImportedItems != 2 {
		t.Fatalf("glance import failed: err=%v rep=%+v", err, gr)
	}

	dashyYML := []byte("pageInfo:\n  title: Dash\nsections:\n  - name: Core\n    items:\n      - title: Router\n        url: http://192.168.1.1\n")
	dr, err := ParseUpload("dashy", "conf.yml", dashyYML)
	if err != nil || dr.Report.ImportedItems != 1 {
		t.Fatalf("dashy import failed: err=%v rep=%+v", err, dr)
	}
}

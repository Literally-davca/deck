package widgets

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"strings"
	"testing"
)

const okSVG = `<svg xmlns="http://www.w3.org/2000/svg"></svg>`

func gzipped(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

func TestCompressedIconsAreUnpackedAndStillChecked(t *testing.T) {
	svc := NewService(t.TempDir())
	got, err := svc.SaveIconUpload("Logo.svgz", gzipped(okSVG))
	if err != nil || got.Name != "custom-logo.svg" {
		t.Fatalf("svgz: %+v %v", got, err)
	}
	if body, _ := svc.ResolveIcon(t.Context(), got.Name); string(body) != okSVG {
		t.Fatalf("stored: %q", body)
	}
	if _, err := svc.SaveIconUpload("evil.svg.gz", gzipped(`<svg onload="x()"></svg>`)); err == nil {
		t.Fatal("compression must not skip the SVG check")
	}
	if _, err := svc.SaveIconUpload("bomb.svg.gz", gzipped(okSVG+strings.Repeat(" ", MaxIconUploadBytes))); err == nil {
		t.Fatal("expected the unpacked size limit")
	}
}

func TestZipSavesEveryIconWithoutOverwriting(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range [][2]string{
		{"light/app.svg", okSVG}, {"dark/app.svg", okSVG}, {"mono/app.svg", okSVG},
		{"../../photo.jpg", "\xff\xd8\xff\xe0data"}, {"anim.gif", "GIF89a.."},
		{"fake.png", "nope"}, {"README.md", "hi"}, {"__MACOSX/._app.svg", "junk"},
	} {
		w, _ := zw.Create(f[0])
		w.Write([]byte(f[1]))
	}
	zw.Close()

	svc := NewService(t.TempDir())
	got, err := svc.SaveIconUpload("pack.zip", b.Bytes())
	if err != nil || got.Count != 5 || len(got.Skipped) != 1 || !strings.HasPrefix(got.Skipped[0], "fake.png") {
		t.Fatalf("%+v %v", got, err)
	}
	list, _ := svc.ListCustomIcons()
	var names []string
	for _, i := range list {
		names = append(names, i.Name)
	}
	want := "custom-anim.gif custom-app-2.svg custom-app-3.svg custom-app.svg custom-photo.jpg"
	if strings.Join(names, " ") != want {
		t.Fatalf("names: %v", names)
	}
}

func TestIconUploadRejectsPrefixedScriptAndKeepsPathsPrivate(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir)
	prefixed := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:x="http://www.w3.org/2000/svg"><x:script>alert(1)</x:script></svg>`
	if _, err := svc.SaveIconUpload("a.svg", []byte(prefixed)); err == nil {
		t.Fatal("namespaced <x:script> accepted")
	}
	if _, err := svc.SaveIconUpload(strings.Repeat("n", 300)+".svg", []byte(okSVG)); err != nil {
		t.Fatalf("long filename: %v", err)
	}
}

func TestIconZipBoundsRejectedEntries(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("ok.svg")
	w.Write([]byte(okSVG))
	for i := 0; i < 1000; i++ {
		w, _ := zw.Create(fmt.Sprintf("bad%d.png", i))
		w.Write([]byte("nope"))
	}
	w, _ = zw.Create("late.svg") // past the attempt limit: never unpacked
	w.Write([]byte(okSVG))
	zw.Close()

	got, err := NewService(t.TempDir()).SaveIconUpload("many.zip", b.Bytes())
	if err != nil || got.Count != 1 || got.SkippedCount != 1001 || len(got.Skipped) != maxSkippedReported {
		t.Fatalf("count=%d skipped=%d listed=%d err=%v", got.Count, got.SkippedCount, len(got.Skipped), err)
	}
}

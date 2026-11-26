package seo

import (
	"archive/zip"
	"bytes"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const base = "https://example.com"

func goodPage(route string) string {
	return `<!doctype html><html lang="en"><head>` +
		`<title>Page ` + route + `</title>` +
		`<meta name="description" content="About ` + route + `.">` +
		`<meta name="robots" content="index,follow">` +
		`<meta property="og:title" content="Page">` +
		`<meta property="og:description" content="About.">` +
		`<meta property="og:image" content="https://example.com/og.png">` +
		`<link rel="canonical" href="https://example.com` + route + `">` +
		`</head><body><main>hi</main></body></html>`
}

func barePage() string {
	return `<!doctype html><html><head><title>x</title></head><body></body></html>`
}

func writeSite(t *testing.T, pages map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range pages {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func zipSite(t *testing.T, pages map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range pages {
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name:               name,
			Method:             zip.Store,
			UncompressedSize64: uint64(len(body)),
			CompressedSize64:   uint64(len(body)),
			CRC32:              crc32.ChecksumIEEE([]byte(body)),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAuditDirOnACleanSite(t *testing.T) {
	root := writeSite(t, map[string]string{
		"index.html":       goodPage("/"),
		"about/index.html": goodPage("/about/"),
	})
	got, err := AuditDir(root, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	if got.PagesAudited != 2 {
		t.Errorf("PagesAudited = %d, want 2", got.PagesAudited)
	}
	if got.Report.Score != 100 {
		t.Errorf("Score = %d, want 100; findings: %v", got.Report.Score, got.Findings)
	}
	// A single-language site with no structured data must have both of those
	// criteria out of the denominator rather than counted as passed.
	want := map[string]bool{"translations-linked": true, "structured-data-valid": true}
	if len(got.Report.NotAssessed) != len(want) {
		t.Fatalf("NotAssessed = %v, want %v", got.Report.NotAssessed, keysOf(want))
	}
	for _, id := range got.Report.NotAssessed {
		if !want[id] {
			t.Errorf("unexpected NotAssessed entry %q", id)
		}
	}
}

func TestAuditDirOnABareSite(t *testing.T) {
	root := writeSite(t, map[string]string{"index.html": barePage()})
	got, err := AuditDir(root, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	if got.Report.Score == 100 {
		t.Fatal("a page with an empty head scored 100")
	}
	if got.Report.Band.Label == "little room for improvement found" {
		t.Errorf("band = %q for a bare page", got.Report.Band.Label)
	}
	ids := map[string]bool{}
	for _, it := range got.Report.Items {
		ids[it.CriterionID] = true
	}
	for _, want := range []string{"canonical-self", "page-describable"} {
		if !ids[want] {
			t.Errorf("no %q item; got %v", want, keysOf(ids))
		}
	}
	// Each scored item must carry both tiers' content.
	for _, it := range got.Report.Items {
		if strings.TrimSpace(it.Opportunity) == "" || strings.TrimSpace(it.Fix) == "" || strings.TrimSpace(it.AskPrompt) == "" {
			t.Errorf("item %q is missing tier content", it.CriterionID)
		}
	}
}

func TestAuditZipMatchesAuditDir(t *testing.T) {
	pages := map[string]string{
		"index.html":       goodPage("/"),
		"about/index.html": barePage(),
		"assets/app.css":   "body{}",
	}
	root := writeSite(t, pages)
	fromDir, err := AuditDir(root, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	raw := zipSite(t, pages)
	fromZip, err := AuditZip(bytes.NewReader(raw), int64(len(raw)), Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	// The same site through two intakes must produce the same verdict, or the
	// product's upload path and its CI path are measuring different things.
	if fromDir.Report.Score != fromZip.Report.Score {
		t.Errorf("dir scored %d, zip scored %d", fromDir.Report.Score, fromZip.Report.Score)
	}
	if fromDir.PagesAudited != fromZip.PagesAudited {
		t.Errorf("dir audited %d pages, zip %d", fromDir.PagesAudited, fromZip.PagesAudited)
	}
	if len(fromDir.Findings) != len(fromZip.Findings) {
		t.Errorf("dir found %d, zip found %d", len(fromDir.Findings), len(fromZip.Findings))
	}
}

// Structured data present but broken must be assessed and must cost its
// weight, where structured data merely absent is neither.
func TestStructuredDataIsScoredOnlyWhenPresent(t *testing.T) {
	broken := strings.Replace(goodPage("/"), "</head>",
		`<script type="application/ld+json">{"@type":"Organization",}</script></head>`, 1)

	withBroken, err := AuditDir(writeSite(t, map[string]string{"index.html": broken}), Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	withNone, err := AuditDir(writeSite(t, map[string]string{"index.html": goodPage("/")}), Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}

	if withNone.Report.Score != 100 {
		t.Errorf("a page with no structured data scored %d — absence is a recommendation, not a defect", withNone.Report.Score)
	}
	if withBroken.Report.Score >= 100 {
		t.Errorf("a page with invalid structured data scored %d", withBroken.Report.Score)
	}
	if withBroken.Report.ApplicableWeight <= withNone.Report.ApplicableWeight {
		t.Errorf("denominator did not grow when structured data became applicable: %d vs %d",
			withBroken.Report.ApplicableWeight, withNone.Report.ApplicableWeight)
	}
}

func TestAuditRefusesWithoutABaseURL(t *testing.T) {
	root := writeSite(t, map[string]string{"index.html": goodPage("/")})
	if _, err := AuditDir(root, Request{}); err == nil {
		t.Error("audited with no base URL — the canonical check would silently weaken")
	}
}

func TestAuditDirReportsAMisZippedProject(t *testing.T) {
	root := writeSite(t, map[string]string{"src/main.go": "package main"})
	_, err := AuditDir(root, Request{BaseURL: base})
	if err == nil || !strings.Contains(err.Error(), "no HTML pages") {
		t.Errorf("got %v, want a no-pages error rather than a clean bill of health", err)
	}
}

func TestAuditTargetsRejectsAnEmptyCorpus(t *testing.T) {
	if _, err := AuditTargets(nil, Request{BaseURL: base}); err == nil {
		t.Error("audited an empty corpus")
	}
}

// The free surface must be derivable from any result and must never carry a
// remedy, because that is the thing being sold.
func TestFreeSurfaceFromARealAudit(t *testing.T) {
	root := writeSite(t, map[string]string{
		"index.html":   barePage(),
		"about.html":   barePage(),
		"pricing.html": barePage(),
	})
	got, err := AuditDir(root, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	free := got.Report.Free()
	if free.Score != got.Report.Score {
		t.Error("free and paid scores differ")
	}
	if free.Disclaimer == "" {
		t.Error("no disclaimer")
	}
	if len(free.Headlines) == 0 {
		t.Fatal("no headlines on a site with findings")
	}
	// The headline must describe the opportunity without naming the fix.
	for _, h := range free.Headlines {
		for _, leak := range []string{"Emit <link", "Give every page", "Add a 1200x630"} {
			if strings.Contains(h.Opportunity, leak) {
				t.Errorf("headline leaked a remedy: %q", h.Opportunity)
			}
		}
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

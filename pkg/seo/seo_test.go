package seo

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/enrich"
	"github.com/ffreis-org/ffreis-seo-core/pkg/gate"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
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

func checksOf(findings []outputcheck.Finding) map[string]int {
	out := map[string]int{}
	for _, f := range findings {
		out[f.Check]++
	}
	return out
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
	if len(got.Findings) != 0 {
		t.Errorf("findings on a clean site: %v", got.Findings)
	}
	// A single-language site with no structured data exercised neither of
	// those checks, and the result has to say so. A consumer that inferred
	// applicability from the empty finding list above would read this as two
	// more passes than the audit established.
	want := []string{
		seorules.CheckCanonicalBelongs,
		seorules.CheckCanonicalSelf,
		seorules.CheckMetaComplete,
		seorules.CheckIndexable,
		seorules.CheckSocialPreviewAsset,
	}
	if strings.Join(got.Assessed, ",") != strings.Join(want, ",") {
		t.Errorf("Assessed = %v, want %v", got.Assessed, want)
	}
}

func TestAuditDirOnABareSite(t *testing.T) {
	root := writeSite(t, map[string]string{"index.html": barePage()})
	got, err := AuditDir(root, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	counts := checksOf(got.Findings)
	for _, want := range []string{seorules.CheckMetaComplete, seorules.CheckCanonicalBelongs} {
		if counts[want] == 0 {
			t.Errorf("no %q finding; got %v", want, counts)
		}
	}
	for _, f := range got.Findings {
		if f.Route == "" || f.Check == "" || f.Message == "" {
			t.Errorf("finding is missing context a caller would need: %+v", f)
		}
	}
}

// The gate's verdict is what a consumer builds on, so the composition is
// asserted here rather than left to the CLI: a bare page must fail, and a page
// whose only fault is discretionary must not.
func TestTheGateReadsAResultDirectly(t *testing.T) {
	bare, err := AuditDir(writeSite(t, map[string]string{"index.html": barePage()}), Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	if v := gate.Default().Verdict(bare.Findings); !v.Failed() {
		t.Errorf("a bare page passed the gate: %+v", v)
	}

	noPreview := strings.Replace(goodPage("/"),
		`<meta property="og:image" content="https://example.com/og.png">`, "", 1)
	tasteOnly, err := AuditDir(writeSite(t, map[string]string{"index.html": noPreview}), Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	v := gate.Default().Verdict(tasteOnly.Findings)
	if len(v.Advisory) == 0 {
		t.Fatalf("a page with no preview image produced no advisory finding: %v", tasteOnly.Findings)
	}
	if v.Failed() {
		t.Errorf("a discretionary finding failed the gate: %+v", v.Blocking)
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
	if len(fromDir.Findings) != len(fromZip.Findings) {
		t.Errorf("dir found %d, zip found %d", len(fromDir.Findings), len(fromZip.Findings))
	}
	if fromDir.PagesAudited != fromZip.PagesAudited {
		t.Errorf("dir audited %d pages, zip %d", fromDir.PagesAudited, fromZip.PagesAudited)
	}
	if strings.Join(fromDir.Assessed, ",") != strings.Join(fromZip.Assessed, ",") {
		t.Errorf("dir assessed %v, zip %v", fromDir.Assessed, fromZip.Assessed)
	}
}

// Structured data present but broken must be both assessed and reported, where
// structured data merely absent is neither. This is the applicability contract
// at its sharpest: the same empty finding list means two different things.
func TestStructuredDataIsAssessedOnlyWhenPresent(t *testing.T) {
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

	if !slices.Contains(withBroken.Assessed, seorules.CheckJSONLDValid) {
		t.Errorf("Assessed = %v, want it to include %q", withBroken.Assessed, seorules.CheckJSONLDValid)
	}
	if checksOf(withBroken.Findings)[seorules.CheckJSONLDValid] == 0 {
		t.Errorf("invalid structured data produced no finding: %v", withBroken.Findings)
	}
	if slices.Contains(withNone.Assessed, seorules.CheckJSONLDValid) {
		t.Errorf("Assessed = %v — a page with no structured data assessed its validity", withNone.Assessed)
	}
	if len(withNone.Findings) != 0 {
		t.Errorf("absent structured data produced findings: %v", withNone.Findings)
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

func TestAuditTargetsIsTheCrawlerSeam(t *testing.T) {
	got, err := AuditTargets([]outputcheck.Target{
		{Route: "/", Lang: "en", HTML: barePage()},
	}, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	if got.PagesAudited != 1 || len(got.Findings) == 0 {
		t.Errorf("result = %+v", got)
	}
}

// ─────────────────────────────────────────────────────────────── the enricher ──

func TestNilEnricherChangesNothing(t *testing.T) {
	root := writeSite(t, map[string]string{"index.html": barePage()})
	without, err := AuditDir(root, Request{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	// The zero value of the field is the whole of the claim: an audit with no
	// enricher is the pure-Go audit, unchanged.
	explicitlyNil, err := AuditDir(root, Request{BaseURL: base, Enricher: nil})
	if err != nil {
		t.Fatal(err)
	}
	if len(without.Findings) != len(explicitlyNil.Findings) ||
		strings.Join(without.Assessed, ",") != strings.Join(explicitlyNil.Assessed, ",") {
		t.Errorf("a nil enricher changed the result: %+v vs %+v", without, explicitlyNil)
	}
}

func TestEnricherFindingsAndAssessedAreMerged(t *testing.T) {
	var seenTargets int
	var seenCtx context.Context
	e := enrich.Func(func(ctx context.Context, targets []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
		seenTargets = len(targets)
		seenCtx = ctx
		return []outputcheck.Finding{
			{Check: "lighthouse_lcp", Route: "/", Lang: "en", Message: "2.4s"},
			{Check: "axe_contrast", Route: "/", Lang: "en", Message: "1.9:1"},
		}, []string{"lighthouse_lcp", "axe_contrast"}, nil
	})

	root := writeSite(t, map[string]string{
		"index.html":       goodPage("/"),
		"about/index.html": goodPage("/about/"),
	})
	got, err := AuditDir(root, Request{BaseURL: base, Enricher: e})
	if err != nil {
		t.Fatal(err)
	}
	if seenTargets != 2 {
		t.Errorf("the enricher saw %d targets, want 2", seenTargets)
	}
	if seenCtx == nil {
		t.Error("the enricher was called with a nil context")
	}
	counts := checksOf(got.Findings)
	if counts["lighthouse_lcp"] != 1 || counts["axe_contrast"] != 1 {
		t.Errorf("enricher findings did not reach the result: %v", counts)
	}
	for _, want := range []string{"axe_contrast", "lighthouse_lcp"} {
		if !slices.Contains(got.Assessed, want) {
			t.Errorf("Assessed = %v, want it to include %q", got.Assessed, want)
		}
	}
	if !sort.StringsAreSorted(got.Assessed) {
		t.Errorf("Assessed = %v, not sorted", got.Assessed)
	}
	// Enricher-supplied checks are checks: the gate has an opinion about them,
	// and with no classification that opinion is "this build is out of date",
	// not silence.
	if v := gate.Default().Verdict(got.Findings); len(v.UnclassifiedChecks()) != 2 || !v.Failed() {
		t.Errorf("unclassified enricher checks did not reach the gate: %+v", v)
	}
}

// An enricher that names a check the engine also assessed must not make the set
// count it twice.
func TestAssessedIsASetAcrossBothSources(t *testing.T) {
	e := enrich.Func(func(context.Context, []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
		return nil, []string{seorules.CheckMetaComplete, "vnu_valid", "vnu_valid", ""}, nil
	})
	got, err := AuditDir(writeSite(t, map[string]string{"index.html": goodPage("/")}),
		Request{BaseURL: base, Enricher: e})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, name := range got.Assessed {
		counts[name]++
	}
	if counts[seorules.CheckMetaComplete] != 1 || counts["vnu_valid"] != 1 {
		t.Errorf("Assessed = %v, want each name once", got.Assessed)
	}
	if counts[""] != 0 {
		t.Errorf("Assessed = %v, want no empty name", got.Assessed)
	}
}

// A browser that would not start must not read as a page with nothing wrong
// with it.
func TestEnricherFailureIsNotACleanResult(t *testing.T) {
	boom := errors.New("chrome exited 1")
	e := enrich.Func(func(context.Context, []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
		return nil, nil, boom
	})
	got, err := AuditDir(writeSite(t, map[string]string{"index.html": goodPage("/")}),
		Request{BaseURL: base, Enricher: e})
	if err == nil {
		t.Fatal("a failing enricher produced a result")
	}
	if !errors.Is(err, enrich.ErrFailed) {
		t.Errorf("err = %v, want it identifiable as an enricher failure", err)
	}
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the enricher's own error preserved", err)
	}
	if len(got.Findings) != 0 || got.PagesAudited != 0 {
		t.Errorf("a failed audit returned a partial result: %+v", got)
	}
}

func TestEnricherGetsTheCallersContext(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "marker")
	var seen any
	e := enrich.Func(func(c context.Context, _ []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
		seen = c.Value(key{})
		return nil, nil, nil
	})
	if _, err := AuditTargets([]outputcheck.Target{{Route: "/", Lang: "en", HTML: goodPage("/")}},
		Request{BaseURL: base, Enricher: e, Context: ctx}); err != nil {
		t.Fatal(err)
	}
	if seen != "marker" {
		t.Error("Request.Context did not reach the enricher — nothing could cancel it")
	}
}

// A correctly annotated bilingual site must audit clean through the whole
// chain -- loader route/lang derivation, then corpus resolution. Checked here
// as well as in pkg/seorules because the defect this pins was an inconsistency
// *between* those two layers, which neither one's own tests could see.
func TestAuditDirAcceptsACorrectlyAnnotatedBilingualSite(t *testing.T) {
	head := func(self string) string {
		return `<!doctype html><html><head>` +
			`<title>Pricing</title>` +
			`<meta name="description" content="What it costs.">` +
			`<meta property="og:title" content="Pricing">` +
			`<meta property="og:description" content="What it costs.">` +
			`<meta property="og:image" content="https://example.com/card.png">` +
			`<link rel="canonical" href="` + self + `">` +
			`<link rel="alternate" hreflang="en" href="https://example.com/en/pricing/">` +
			`<link rel="alternate" hreflang="pt" href="https://example.com/pt/pricing/">` +
			`<link rel="alternate" hreflang="x-default" href="https://example.com/en/pricing/">` +
			`</head><body><h1>Pricing</h1></body></html>`
	}
	root := t.TempDir()
	for rel, self := range map[string]string{
		"en/pricing/index.html": "https://example.com/en/pricing/",
		"pt/pricing/index.html": "https://example.com/pt/pricing/",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(head(self)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := AuditDir(root, Request{BaseURL: "https://example.com"})
	if err != nil {
		t.Fatalf("AuditDir: %v", err)
	}
	if result.PagesAudited != 2 {
		t.Fatalf("audited %d pages, want 2", result.PagesAudited)
	}
	for _, f := range result.Findings {
		if f.Check == seorules.CheckHreflangReciprocal {
			t.Errorf("correct bilingual site reported: %s", f.Message)
		}
	}
}

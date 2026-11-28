package loader

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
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

// buildZip writes entries verbatim, including names a well-behaved zip writer
// would reject — which is the point, since the loader's job is to survive
// archives that were not well-behaved.
func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name:               name,
			Method:             zip.Store,
			UncompressedSize64: uint64(len(body)),
			CompressedSize64:   uint64(len(body)),
			CRC32:              crc(body),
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

func crc(s string) uint32 {
	var table [256]uint32
	for i := range table {
		c := uint32(i)
		for range 8 {
			if c&1 != 0 {
				c = 0xEDB88320 ^ (c >> 1)
			} else {
				c >>= 1
			}
		}
		table[i] = c
	}
	c := ^uint32(0)
	for i := 0; i < len(s); i++ {
		c = table[(c^uint32(s[i]))&0xFF] ^ (c >> 8)
	}
	return ^c
}

func routes(t *testing.T, root string, opts Options) map[string]string {
	t.Helper()
	site, err := FromDir(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, tg := range site.Targets {
		out[tg.Lang+"|"+tg.Route] = tg.HTML
	}
	return out
}

func TestFromDirDerivesRoutesForBothURLStyles(t *testing.T) {
	root := writeTree(t, map[string]string{
		"index.html":          "home",
		"about/index.html":    "about-clean",
		"pricing.html":        "pricing-ext",
		"assets/style.css":    "not html",
		"deep/a/b/index.html": "deep",
	})
	got := routes(t, root, Options{})
	want := map[string]string{
		"|/":          "home",
		"|/about/":    "about-clean",
		"|/pricing":   "pricing-ext",
		"|/deep/a/b/": "deep",
	}
	if len(got) != len(want) {
		t.Fatalf("loaded %d pages, want %d: %v", len(got), len(want), keys(got))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("route %q = %q, want %q", k, got[k], v)
		}
	}
}

// A site emitting both /about/ and /about has two pages competing for one URL.
// Collapsing them would hide that by reporting one page twice.
func TestCleanAndExtensionRoutesStayDistinct(t *testing.T) {
	root := writeTree(t, map[string]string{
		"about/index.html": "clean",
		"about.html":       "ext",
	})
	got := routes(t, root, Options{})
	if got["|/about/"] != "clean" || got["|/about"] != "ext" {
		t.Errorf("styles collapsed: %v", got)
	}
}

func TestFromDirSplitsExplicitLanguages(t *testing.T) {
	root := writeTree(t, map[string]string{
		"en/index.html":   "en-home",
		"en/pricing.html": "en-pricing",
		"pt/index.html":   "pt-home",
		"pt/pricing.html": "pt-pricing",
	})
	got := routes(t, root, Options{Langs: []string{"en", "pt"}})
	for _, want := range []string{"en|/", "en|/pricing", "pt|/", "pt|/pricing"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %q; got %v", want, keys(got))
		}
	}
}

func TestInferLangs(t *testing.T) {
	cases := []struct {
		name string
		rels []string
		want []string
	}{
		{
			name: "two language dirs",
			rels: []string{"en/index.html", "pt/index.html"},
			want: []string{"en", "pt"},
		},
		{
			name: "one language dir beside root pages",
			rels: []string{"index.html", "pt/index.html"},
			want: []string{"pt"},
		},
		{
			// A site whose every page lives under one prefix behaves exactly
			// like a site with a prefix; stripping it would rewrite every route.
			name: "single language dir and nothing else",
			rels: []string{"en/index.html", "en/pricing.html"},
			want: nil,
		},
		{
			name: "region subtags",
			rels: []string{"pt-br/index.html", "en-us/index.html"},
			want: []string{"en-us", "pt-br"},
		},
		{
			name: "ordinary directories are not languages",
			rels: []string{"index.html", "blog/index.html", "docs/index.html"},
			want: nil,
		},
		{
			// "docs" and "blog" are not 2-letter, but "fr" here is a real
			// section name collision risk; with root pages present it is read
			// as a language, which is the documented trade-off.
			name: "flat site",
			rels: []string{"index.html", "about.html"},
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InferLangs(tc.rels)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("InferLangs(%v) = %v, want %v", tc.rels, got, tc.want)
			}
		})
	}
}

func TestFromDirReportsAnEmptyTreeDistinctly(t *testing.T) {
	root := writeTree(t, map[string]string{"src/main.go": "package main"})
	_, err := FromDir(root, Options{})
	if !errors.Is(err, ErrNoPages) {
		t.Errorf("got %v, want ErrNoPages — zipping the source folder instead of the build is the most common intake mistake", err)
	}
}

func TestFromZipLoadsPages(t *testing.T) {
	raw := buildZip(t, map[string]string{
		"index.html":       "home",
		"about/index.html": "about",
		"style.css":        "ignored",
	})
	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	targets := site.Targets
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("loaded %d pages, want 2", len(targets))
	}
	seen := map[string]bool{}
	for _, tg := range targets {
		seen[tg.Route] = true
	}
	if !seen["/"] || !seen["/about/"] {
		t.Errorf("routes = %v", seen)
	}
}

// Zip slip. The loader never extracts, so an escaping entry cannot reach the
// filesystem — but it is still refused rather than skipped, because an archive
// built to escape is not the site that was submitted.
func TestFromZipRefusesEscapingEntries(t *testing.T) {
	for _, bad := range []string{
		"../outside.html",
		"a/../../outside.html",
		"/etc/passwd.html",
		`..\..\outside.html`,
		`C:/windows/x.html`,
	} {
		t.Run(bad, func(t *testing.T) {
			raw := buildZip(t, map[string]string{"index.html": "home", bad: "evil"})
			_, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
			if err == nil {
				t.Fatalf("entry %q was accepted", bad)
			}
			if !strings.Contains(err.Error(), "escapes") {
				t.Errorf("entry %q gave %v, want an escape refusal", bad, err)
			}
		})
	}
}

// A nested path that merely *contains* ".." segments resolving back inside is
// legitimate and must still load, or the refusal becomes a false positive.
func TestFromZipAcceptsInwardRelativePaths(t *testing.T) {
	raw := buildZip(t, map[string]string{"a/b/../index.html": "home"})
	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	targets := site.Targets
	if err != nil {
		t.Fatalf("inward path refused: %v", err)
	}
	if len(targets) != 1 || targets[0].Route != "/a/" {
		t.Errorf("got %+v, want one page at /a/", targets)
	}
}

func TestFromZipEnforcesFileCount(t *testing.T) {
	files := map[string]string{}
	for i := range 12 {
		files[string(rune('a'+i))+".html"] = "x"
	}
	raw := buildZip(t, files)
	_, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{Limits: Limits{MaxFiles: 5}})
	if err == nil || !strings.Contains(err.Error(), "more than 5") {
		t.Errorf("got %v, want a file-count refusal", err)
	}
}

func TestFromZipEnforcesPerFileSize(t *testing.T) {
	raw := buildZip(t, map[string]string{"index.html": strings.Repeat("x", 500)})
	_, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{Limits: Limits{MaxFileBytes: 100}})
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("got %v, want a per-file refusal", err)
	}
}

func TestFromZipEnforcesTotalSize(t *testing.T) {
	raw := buildZip(t, map[string]string{
		"a.html": strings.Repeat("x", 80),
		"b.html": strings.Repeat("y", 80),
		"c.html": strings.Repeat("z", 80),
	})
	_, err := FromZip(bytes.NewReader(raw), int64(len(raw)),
		Options{Limits: Limits{MaxFileBytes: 100, MaxTotalBytes: 150}})
	if err == nil || !strings.Contains(err.Error(), "total limit") {
		t.Errorf("got %v, want a total-size refusal", err)
	}
}

// A header may declare any size. The limit must hold on bytes actually read,
// so an under-declared entry cannot slip past the cheap pre-check.
func TestFromZipEnforcesSizeOnBytesRead(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateRaw(&zip.FileHeader{
		Name:               "index.html",
		Method:             zip.Store,
		UncompressedSize64: 1, // lies
		CRC32:              crc(strings.Repeat("x", 400)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(strings.Repeat("x", 400))); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	_, err = FromZip(bytes.NewReader(raw), int64(len(raw)), Options{Limits: Limits{MaxFileBytes: 100}})
	if err == nil {
		t.Error("an entry under-declaring its size was accepted at full length")
	}
}

func TestFromZipReportsAnArchiveWithNoPages(t *testing.T) {
	raw := buildZip(t, map[string]string{"src/main.go": "package main"})
	_, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	if !errors.Is(err, ErrNoPages) {
		t.Errorf("got %v, want ErrNoPages", err)
	}
}

func TestFromZipRejectsNonArchive(t *testing.T) {
	raw := []byte("this is not a zip")
	if _, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{}); err == nil {
		t.Error("non-archive accepted")
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The sitemap is a site-level file, not a page, so it reaches a rule only if
// the loader carries it. A zip is never extracted, which makes the loader the
// only place those bytes can enter at all.
const aSitemap = `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
	`<url><loc>https://example.com/</loc></url></urlset>`

func TestFromDirCarriesTheSitemap(t *testing.T) {
	root := writeTree(t, map[string]string{
		"index.html":  "<html></html>",
		"sitemap.xml": aSitemap,
	})
	site, err := FromDir(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if string(site.Sitemap) != aSitemap {
		t.Errorf("sitemap not carried: %q", site.Sitemap)
	}
	// And it is not mistaken for a page.
	if len(site.Targets) != 1 {
		t.Errorf("loaded %d targets, want only the page", len(site.Targets))
	}
}

func TestFromZipCarriesTheSitemap(t *testing.T) {
	raw := buildZip(t, map[string]string{
		"index.html":  "<html></html>",
		"sitemap.xml": aSitemap,
	})
	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if string(site.Sitemap) != aSitemap {
		t.Errorf("sitemap not carried: %q", site.Sitemap)
	}
	if len(site.Targets) != 1 {
		t.Errorf("loaded %d targets, want only the page", len(site.Targets))
	}
}

// Absent is not an error. A site that ships no sitemap is reported as
// unassessed, which is a different statement from failing a check.
func TestSitemapIsOptional(t *testing.T) {
	root := writeTree(t, map[string]string{"index.html": "<html></html>"})
	site, err := FromDir(root, Options{})
	if err != nil {
		t.Fatalf("a site with no sitemap failed to load: %v", err)
	}
	if site.Sitemap != nil {
		t.Errorf("invented a sitemap: %q", site.Sitemap)
	}
}

// The sitemap must not be the one unbounded entry in an otherwise bounded
// archive, in either intake path.
func TestSitemapIsSubjectToTheSizeLimit(t *testing.T) {
	big := strings.Repeat("x", 500)
	t.Run("dir", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"index.html":  "<html></html>",
			"sitemap.xml": big,
		})
		if _, err := FromDir(root, Options{Limits: Limits{MaxFileBytes: 100}}); err == nil {
			t.Error("an oversized sitemap was accepted")
		}
	})
	t.Run("zip", func(t *testing.T) {
		raw := buildZip(t, map[string]string{
			"index.html":  "<html></html>",
			"sitemap.xml": big,
		})
		if _, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{Limits: Limits{MaxFileBytes: 100}}); err == nil {
			t.Error("an oversized sitemap was accepted")
		}
	})
}

// A sitemap entry naming a path outside the archive root is refused like any
// other escaping entry, rather than quietly becoming the site's sitemap.
func TestEscapingSitemapEntryIsRefused(t *testing.T) {
	raw := buildZip(t, map[string]string{
		"index.html":     "<html></html>",
		"../sitemap.xml": aSitemap,
	})
	if _, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{}); err == nil {
		t.Error("an escaping sitemap entry was accepted")
	}
}

// NOTE: there is deliberately no test for the 2^63 declared-size case.
//
// An int64 conversion of UncompressedSize64 wraps negative there, so the
// cheap pre-check is skipped -- but readCapped then refuses on bytes actually
// read, and a header claiming 2^63 bytes cannot be backed by real content, so
// the archive is corrupt and FromZip fails either way. A black-box test
// written for it passes against both the correct and the incorrect
// comparison, for the wrong reason. That indistinguishability is the point:
// it is why this is a bypassable pre-check rather than a zip-bomb hole.

// robots.txt is the second site-level file, carried for the same reason as the
// sitemap: the rule that judges it has nothing to read it from, and a zip is
// never extracted.
const aRobotsTxt = "User-agent: *\nAllow: /\nSitemap: https://example.com/sitemap.xml\n"

func TestBothIntakePathsCarryRobots(t *testing.T) {
	files := map[string]string{
		"index.html":  "<html></html>",
		"robots.txt":  aRobotsTxt,
		"sitemap.xml": aSitemap,
	}
	t.Run("dir", func(t *testing.T) {
		site, err := FromDir(writeTree(t, files), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if string(site.Robots) != aRobotsTxt {
			t.Errorf("robots.txt not carried: %q", site.Robots)
		}
		if len(site.Targets) != 1 {
			t.Errorf("loaded %d targets; robots.txt and sitemap.xml are not pages", len(site.Targets))
		}
	})
	t.Run("zip", func(t *testing.T) {
		raw := buildZip(t, files)
		site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if string(site.Robots) != aRobotsTxt {
			t.Errorf("robots.txt not carried: %q", site.Robots)
		}
		if len(site.Targets) != 1 {
			t.Errorf("loaded %d targets; robots.txt and sitemap.xml are not pages", len(site.Targets))
		}
	})
}

func TestRobotsIsOptional(t *testing.T) {
	site, err := FromDir(writeTree(t, map[string]string{"index.html": "<html></html>"}), Options{})
	if err != nil {
		t.Fatalf("a site with no robots.txt failed to load: %v", err)
	}
	if site.Robots != nil {
		t.Errorf("invented a robots.txt: %q", site.Robots)
	}
}

func TestRobotsIsSubjectToTheSizeLimit(t *testing.T) {
	big := strings.Repeat("x", 500)
	files := map[string]string{"index.html": "<html></html>", "robots.txt": big}
	t.Run("dir", func(t *testing.T) {
		if _, err := FromDir(writeTree(t, files), Options{Limits: Limits{MaxFileBytes: 100}}); err == nil {
			t.Error("an oversized robots.txt was accepted")
		}
	})
	t.Run("zip", func(t *testing.T) {
		raw := buildZip(t, files)
		if _, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{Limits: Limits{MaxFileBytes: 100}}); err == nil {
			t.Error("an oversized robots.txt was accepted")
		}
	})
}

// Both site-level files count against the total, so neither can be the one
// unbounded entry in an otherwise bounded archive.
func TestSiteFilesCountAgainstTheTotalLimit(t *testing.T) {
	page := "<html>" + strings.Repeat("x", 200) + "</html>"
	raw := buildZip(t, map[string]string{
		"index.html":  page,
		"sitemap.xml": strings.Repeat("s", 200),
		"robots.txt":  strings.Repeat("r", 200),
	})
	_, err := FromZip(bytes.NewReader(raw), int64(len(raw)),
		Options{Limits: Limits{MaxFileBytes: 1 << 10, MaxTotalBytes: 300, MaxFiles: 10}})
	if err == nil {
		t.Error("the site-level files were not counted against the total limit")
	}
}

// An escaping robots.txt is refused like any other escaping entry, rather than
// quietly becoming the site's robots.txt.
func TestEscapingRobotsEntryIsRefused(t *testing.T) {
	raw := buildZip(t, map[string]string{
		"index.html":    "<html></html>",
		"../robots.txt": aRobotsTxt,
	})
	if _, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{}); err == nil {
		t.Error("an escaping robots.txt entry was accepted")
	}
}

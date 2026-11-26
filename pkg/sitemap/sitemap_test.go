package sitemap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "sitemap.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func TestLoadConfig(t *testing.T) {
	_, path := writeConfig(t, `# the fleet's sitemap config
base_url: "https://example.com"
default_lastmod: 2026-01-02
urls:
  - path: /
    changefreq: daily
    priority: "1.0"
  - path: /about/
    lastmod: 2026-03-04
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://example.com" {
		t.Errorf("BaseURL = %q — quotes should be stripped", cfg.BaseURL)
	}
	if cfg.DefaultLastmod != "2026-01-02" {
		t.Errorf("DefaultLastmod = %q", cfg.DefaultLastmod)
	}
	if len(cfg.URLs) != 2 {
		t.Fatalf("URLs = %d, want 2", len(cfg.URLs))
	}
	if cfg.URLs[0].Path != "/" || cfg.URLs[0].Changefreq != "daily" || cfg.URLs[0].Priority != "1.0" {
		t.Errorf("first url = %+v", cfg.URLs[0])
	}
	if cfg.URLs[1].Path != "/about/" || cfg.URLs[1].Lastmod != "2026-03-04" {
		t.Errorf("second url = %+v", cfg.URLs[1])
	}
}

func TestLoadConfigMissingFile(t *testing.T) {
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Error("a missing config was accepted")
	}
}

// Every rejected config is a key or shape the generator would otherwise have
// to guess at. A typo'd key that silently does nothing is the failure mode
// worth preventing: the sitemap still generates, just without the field.
func TestLoadConfigRejects(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"top-level line that is not key: value", "base_url\n", "expected key: value"},
		{"unsupported top-level key", "base_rul: https://x.test\n", "unsupported key"},
		{"url field before any entry", "urls:\n  path: /\n", "without '-' entry"},
		{"unsupported url key", "urls:\n  - pth: /\n", "unsupported url key"},
		{"url entry that is not key: value", "urls:\n  - path\n", "expected - key: value"},
		{"url line that is not key: value", "urls:\n  - path: /\n    priority\n", "expected key: value in url item"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, path := writeConfig(t, tc.body)
			_, err := LoadConfig(path)
			if err == nil {
				t.Fatalf("accepted %q", tc.body)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

// Known limitation of the hand-rolled parser, pinned here rather than fixed.
//
// A list marker on its own line — "-" or "- " — is valid YAML that this parser
// rejects, in both spellings: lines are trimmed before the "- " prefix test, so
// a marker with nothing after it can never match. The error it then gives
// ("url field without '-' entry") points at the *following* line rather than at
// the marker.
//
// Two consequences worth knowing. An entry's first field must share the
// marker's line (`- path: /`), which is what the other tests here use. And
// startNewURLItem's `itemKV == ""` branch is unreachable for the same reason —
// dead code, left in place rather than removed.
//
// It is all left alone deliberately. This package was lifted from
// ffreis-website-compiler with no behaviour change, so that the compiler's
// adoption of this module can be verified as a no-op against its own test
// suite; changing the parser in the same move would forfeit that. These tests
// document the current contract, so a later fix is a visible, intentional
// change to it. See the follow-up list in AGENTS.md.
func TestLoadConfigRejectsAListMarkerAloneOnItsLine(t *testing.T) {
	for _, marker := range []string{"-", "- "} {
		_, path := writeConfig(t, "base_url: https://example.com\nurls:\n  "+marker+"\n    path: /\n")
		if _, err := LoadConfig(path); err == nil {
			t.Errorf("marker %q is now accepted — if that was intentional, replace this test "+
				"with one asserting the new behaviour and say so in the commit", marker)
		}
	}
}

// The accepted spelling: the entry's first field shares the marker's line, and
// further fields follow on their own lines.
func TestLoadConfigAttachesFieldsFollowingTheMarkerLine(t *testing.T) {
	_, path := writeConfig(t, "base_url: https://example.com\nurls:\n  - path: /\n    changefreq: weekly\n    priority: \"0.8\"\n")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.URLs) != 1 {
		t.Fatalf("URLs = %+v", cfg.URLs)
	}
	if cfg.URLs[0].Changefreq != "weekly" || cfg.URLs[0].Priority != "0.8" {
		t.Errorf("continuation fields were not attached to the entry: %+v", cfg.URLs[0])
	}
}

func TestLoadConfigIgnoresCommentsAndBlankLines(t *testing.T) {
	_, path := writeConfig(t, "\n# comment\nbase_url: https://example.com\n\n# another\nurls:\n\n  - path: /\n")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.URLs) != 1 {
		t.Errorf("URLs = %+v", cfg.URLs)
	}
}

func TestUnquoteYAML(t *testing.T) {
	cases := map[string]string{
		`"quoted"`: "quoted",
		`'quoted'`: "quoted",
		`bare`:     "bare",
		`"`:        `"`,
		``:         ``,
		`"mixed'`:  `"mixed'`,
		`a "b" c`:  `a "b" c`,
	}
	for in, want := range cases {
		if got := unquoteYAML(in); got != want {
			t.Errorf("unquoteYAML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildLoc(t *testing.T) {
	cases := []struct {
		base, path, want string
	}{
		{"https://example.com", "/", "https://example.com/"},
		{"https://example.com", "/about/", "https://example.com/about/"},
		{"https://example.com", "about/", "https://example.com/about/"},
		// An absolute path in the config wins outright, which is how a config
		// points at a URL on another host without the base being prepended.
		{"https://example.com", "https://other.test/x", "https://other.test/x"},
		{"https://example.com", "http://other.test/x", "http://other.test/x"},
	}
	for _, tc := range cases {
		if got := buildLoc(tc.base, tc.path); got != tc.want {
			t.Errorf("buildLoc(%q, %q) = %q, want %q", tc.base, tc.path, got, tc.want)
		}
	}
}

func TestGenerateXML(t *testing.T) {
	cfg := Config{
		BaseURL:        "https://example.com",
		DefaultLastmod: "2026-01-01",
		URLs: []URLItem{
			{Path: "/", Changefreq: "daily", Priority: "1.0"},
			{Path: "/about/", Lastmod: "2026-02-03"},
		},
	}
	out, err := GenerateXML(cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`,
		`<loc>https://example.com/</loc>`,
		`<loc>https://example.com/about/</loc>`,
		`<lastmod>2026-01-01</lastmod>`, // the default, applied to the first url
		`<lastmod>2026-02-03</lastmod>`, // the explicit one on the second
		`<changefreq>daily</changefreq>`,
		`<priority>1.0</priority>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q:\n%s", want, got)
		}
	}
	// Empty optional fields must be omitted rather than emitted empty: an
	// empty <changefreq/> is invalid against the schema.
	if strings.Contains(got, "<changefreq></changefreq>") || strings.Contains(got, "<priority></priority>") {
		t.Errorf("empty optional elements were emitted:\n%s", got)
	}
}

func TestGenerateXMLOmitsLastmodWhenThereIsNone(t *testing.T) {
	out, err := GenerateXML(Config{BaseURL: "https://example.com", URLs: []URLItem{{Path: "/"}}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "lastmod") {
		t.Errorf("a url with no lastmod and no default emitted one:\n%s", out)
	}
}

func TestGenerateXMLRejectsAnEmptyPath(t *testing.T) {
	for _, path := range []string{"", "   "} {
		_, err := GenerateXML(Config{BaseURL: "https://example.com", URLs: []URLItem{{Path: path}}}, t.TempDir())
		if err == nil {
			t.Errorf("path %q was accepted — it would emit the base URL as a duplicate entry", path)
		}
	}
}

func TestGenerateXMLRejectsAMalformedLastmod(t *testing.T) {
	for _, bad := range []string{"2026-1-1", "01-02-2026", "yesterday", "2026-02-03T00:00:00Z"} {
		_, err := GenerateXML(
			Config{BaseURL: "https://example.com", URLs: []URLItem{{Path: "/", Lastmod: bad}}},
			t.TempDir())
		if err == nil {
			t.Errorf("lastmod %q was accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), "YYYY-MM-DD") {
			t.Errorf("lastmod %q gave %q, want it to name the required format", bad, err)
		}
	}
}

// lastmod_from reads a real file's mtime, which is how a page's date follows
// its source rather than being maintained by hand in two places.
func TestResolveLastmodFromAFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "content", "about.md")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(src, when, when); err != nil {
		t.Fatal(err)
	}

	t.Run("relative to the website root", func(t *testing.T) {
		got, err := resolveLastmod(Config{}, URLItem{Path: "/about/", LastmodFrom: "content/about.md"}, root)
		if err != nil {
			t.Fatal(err)
		}
		if got != "2026-05-06" {
			t.Errorf("lastmod = %q, want 2026-05-06", got)
		}
	})

	t.Run("absolute path", func(t *testing.T) {
		got, err := resolveLastmod(Config{}, URLItem{Path: "/about/", LastmodFrom: src}, "/nowhere")
		if err != nil {
			t.Fatal(err)
		}
		if got != "2026-05-06" {
			t.Errorf("lastmod = %q", got)
		}
	})

	t.Run("missing source is an error, not a silent empty", func(t *testing.T) {
		_, err := resolveLastmod(Config{}, URLItem{Path: "/x/", LastmodFrom: "content/absent.md"}, root)
		if err == nil {
			t.Fatal("a missing lastmod_from source was accepted")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("got %q", err)
		}
	})
}

// Precedence matters: an explicit lastmod must win over lastmod_from, which
// must win over the config default. Otherwise a per-page override is silently
// ignored.
func TestResolveLastmodPrecedence(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.md")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(src, when, when); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DefaultLastmod: "2000-01-01"}

	got, err := resolveLastmod(cfg, URLItem{Path: "/", Lastmod: "2026-09-09", LastmodFrom: "a.md"}, root)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2026-09-09" {
		t.Errorf("explicit lastmod = %q, want it to win", got)
	}

	got, err = resolveLastmod(cfg, URLItem{Path: "/", LastmodFrom: "a.md"}, root)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2020-01-01" {
		t.Errorf("lastmod_from = %q, want it to beat the default", got)
	}

	got, err = resolveLastmod(cfg, URLItem{Path: "/"}, root)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2000-01-01" {
		t.Errorf("fallback = %q, want the config default", got)
	}
}

func TestGenerateXMLOnAnEmptyURLSet(t *testing.T) {
	out, err := GenerateXML(Config{BaseURL: "https://example.com"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "<urlset") {
		t.Errorf("an empty config should still produce a well-formed urlset:\n%s", out)
	}
}

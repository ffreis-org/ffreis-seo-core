// Package loader turns a built site into the Targets the engine audits.
//
// Three sources produce the same []Target, which is the reason the audit engine
// needed no change to serve a product: a directory (what CI already has), a zip
// archive (what someone uploads), and a crawl (what a URL gives). Only the
// first two live here; a crawl needs a network and a browser, which this module
// deliberately does not own.
package loader

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// Limits bound what a single untrusted archive may expand into.
//
// They exist because the product's intake accepts a zip from anyone. A 50 KB
// archive can declare petabytes of decompressed content, and the failure is not
// a bad report — it is the worker dying, which looks identical to a bug in the
// audit. Every limit is checked while reading rather than after, so the process
// never holds more than the limit allows.
type Limits struct {
	// MaxFiles caps the number of entries read from the archive.
	MaxFiles int
	// MaxFileBytes caps one decompressed file.
	MaxFileBytes int64
	// MaxTotalBytes caps the decompressed total.
	MaxTotalBytes int64
}

// DefaultLimits is sized for a real static site rather than for the largest
// plausible one: a site that exceeds these is better served by being told so
// than by a report that took ten minutes to produce.
var DefaultLimits = Limits{
	MaxFiles:      5000,
	MaxFileBytes:  8 << 20,   // 8 MiB — a generated HTML page far larger than any real one
	MaxTotalBytes: 256 << 20, // 256 MiB decompressed
}

func (l Limits) withDefaults() Limits {
	if l.MaxFiles <= 0 {
		l.MaxFiles = DefaultLimits.MaxFiles
	}
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = DefaultLimits.MaxFileBytes
	}
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = DefaultLimits.MaxTotalBytes
	}
	return l
}

// Options configures route and language derivation.
type Options struct {
	// Langs names the language subtrees, e.g. []string{"en","pt"}. When empty
	// the loader infers them; see [InferLangs].
	Langs []string
	// Limits bounds archive expansion. The zero value means [DefaultLimits].
	Limits Limits
}

// ErrNoPages reports an archive or directory that held no HTML.
//
// It is a distinct error because it is the most common thing a person does
// wrong — zipping the project folder rather than the built output — and "no
// pages found" plus the names of what *was* there is actionable, where a
// report of zero findings reads as a clean bill of health.
var ErrNoPages = errors.New("no HTML pages found")

// SitemapName is the sitemap's path relative to the output root. Only the
// root sitemap is read: a sitemap index naming others is validated as the
// index it is, and following it would mean fetching URLs, which this module
// deliberately never does.
const SitemapName = "sitemap.xml"

// RobotsName is robots.txt's path relative to the output root. Like the
// sitemap it is a site-level file, and like the sitemap it is read here
// because the rule that judges it has nothing to read it from.
const RobotsName = "robots.txt"

// Site is everything one audit input provides: the pages, and the site-level
// files that are not pages.
//
// The sitemap is carried here rather than read by the rule that validates it,
// because the rule has nothing to read it from. A dist directory has a
// filesystem, but a zip upload is never extracted (see [FromZip]) and the
// engine performs no IO of its own, so the loader is the only place these
// bytes can enter.
type Site struct {
	Targets []outputcheck.Target
	// Sitemap is the raw bytes of sitemap.xml at the output root, nil when
	// the input shipped none.
	Sitemap []byte
	// Robots is the raw bytes of robots.txt at the output root, nil when the
	// input shipped none.
	Robots []byte
}

// FromDir loads every .html file under root.
func FromDir(root string, opts Options) (Site, error) {
	limits := opts.Limits.withDefaults()
	abs, err := filepath.Abs(root)
	if err != nil {
		return Site{}, err
	}
	var rels []string
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A symlink is reported as neither a regular file nor a dir by WalkDir,
		// so it is skipped here without a special case: following one out of
		// the tree is exactly what this must not do.
		if !d.Type().IsRegular() || !isHTML(p) {
			return nil
		}
		rel, err := filepath.Rel(abs, p)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return Site{}, err
	}
	if len(rels) == 0 {
		return Site{}, fmt.Errorf("%w under %s", ErrNoPages, root)
	}
	sort.Strings(rels)

	langs := opts.Langs
	if len(langs) == 0 {
		langs = InferLangs(rels)
	}

	targets := make([]outputcheck.Target, 0, len(rels))
	for _, rel := range rels {
		// rel was produced by filepath.Rel against abs during the WalkDir
		// above and is rejoined to that same abs, so it cannot name anything
		// the walk did not already visit.
		body, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(rel)))
		if err != nil {
			return Site{}, err
		}
		lang, route := split(rel, langs)
		targets = append(targets, outputcheck.Target{
			Route: route, Lang: lang, HTML: string(body), Root: abs,
		})
	}

	sitemap, err := readSiteFile(filepath.Join(abs, SitemapName), SitemapName, limits.MaxFileBytes)
	if err != nil {
		return Site{}, err
	}
	robots, err := readSiteFile(filepath.Join(abs, RobotsName), RobotsName, limits.MaxFileBytes)
	if err != nil {
		return Site{}, err
	}
	return Site{Targets: targets, Sitemap: sitemap, Robots: robots}, nil
}

// readSiteFile reads one site-level file when there is one. Absent is not an
// error: a site that ships no sitemap or no robots.txt is reported as
// unassessed, not as a defect.
func readSiteFile(p, name string, limit int64) ([]byte, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than the %d-byte limit", name, limit)
	}
	return body, nil
}

// FromZip loads every .html entry in an archive.
//
// Nothing is written to disk: pages are decompressed into memory and handed
// straight to the engine, which performs no IO of its own. That keeps the
// intake path free of the whole class of defects that comes from unpacking an
// untrusted archive onto a filesystem — there is no path to traverse out of,
// because there is no extraction.
func FromZip(r io.ReaderAt, size int64, opts Options) (Site, error) {
	limits := opts.Limits.withDefaults()
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Site{}, fmt.Errorf("not a readable zip archive: %w", err)
	}

	type entry struct {
		rel  string
		file *zip.File
	}
	var entries []entry
	var sitemapEntry, robotsEntry *zip.File
	for _, f := range zr.File {
		// The escape check comes before the mode check, not after.
		//
		// An entry naming a path outside the archive root is not merely
		// skipped quietly: an archive containing one was built to escape, and
		// continuing to audit the rest would report on a site that is not the
		// one submitted. That reasoning does not depend on the entry's mode,
		// but the check used to: directory and symlink entries were skipped by
		// the mode test above before they were ever examined, so `../x.html`
		// with a directory mode set was silently ignored and the rest of the
		// archive audited. Nothing was ever extracted either way — the refusal
		// is about not reporting on the wrong site, not about traversal.
		rel, ok := safeRel(f.Name)
		if !ok {
			return Site{}, fmt.Errorf("archive entry %q escapes the archive root", f.Name)
		}
		if f.FileInfo().IsDir() || !f.Mode().IsRegular() {
			continue
		}
		if rel == SitemapName {
			sitemapEntry = f
			continue
		}
		if rel == RobotsName {
			robotsEntry = f
			continue
		}
		if !isHTML(rel) {
			continue
		}
		if len(entries) >= limits.MaxFiles {
			return Site{}, fmt.Errorf("archive holds more than %d HTML pages", limits.MaxFiles)
		}
		entries = append(entries, entry{rel: rel, file: f})
	}
	if len(entries) == 0 {
		return Site{}, fmt.Errorf("%w in the archive", ErrNoPages)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })

	rels := make([]string, len(entries))
	for i, e := range entries {
		rels[i] = e.rel
	}
	langs := opts.Langs
	if len(langs) == 0 {
		langs = InferLangs(rels)
	}

	// scan-fix(gosec:G115): declared sizes are compared in uint64.
	//
	// UncompressedSize64 is a uint64 read straight out of an
	// attacker-controlled zip header. Converting it to int64 first wraps
	// NEGATIVE for any declared size at or above 2^63, so
	// `declared > MaxFileBytes` was false for exactly the most absurd headers
	// and the early refusal was silently skipped. The byte-level guard in
	// readCapped still held — nothing could actually over-allocate — so the
	// consequence was a bypassable cheap pre-check, not a zip bomb. It is also
	// not usefully testable: a header claiming 2^63 bytes cannot be backed by
	// real content, so the archive is corrupt and FromZip refuses either way.
	// See the note in loader_test.go.
	//
	// The conversion itself is safe and gosec cannot see why: withDefaults()
	// above replaces any MaxFileBytes <= 0, so it is always positive here and
	// cannot wrap. Declared once for both the page loop and the sitemap entry,
	// because two copies of this reasoning is how the two drift apart.
	maxFileBytes := uint64(limits.MaxFileBytes) //nolint:gosec // G115: withDefaults() guarantees MaxFileBytes > 0, so this cannot wrap.

	var total int64
	targets := make([]outputcheck.Target, 0, len(entries))
	for _, e := range entries {
		// The declared size is not trusted: a zip header can claim anything, so
		// the limit is enforced on bytes actually read. The declared size is
		// still checked first, because refusing before decompressing is
		// cheaper than refusing after.
		if declared := e.file.UncompressedSize64; declared > maxFileBytes {
			return Site{}, fmt.Errorf("%s declares %d bytes, over the %d-byte page limit", e.rel, declared, limits.MaxFileBytes)
		}
		body, err := readCapped(e.file, limits.MaxFileBytes)
		if err != nil {
			return Site{}, fmt.Errorf("%s: %w", e.rel, err)
		}
		total += int64(len(body))
		if total > limits.MaxTotalBytes {
			return Site{}, fmt.Errorf("archive expands past the %d-byte total limit", limits.MaxTotalBytes)
		}
		lang, route := split(e.rel, langs)
		targets = append(targets, outputcheck.Target{Route: route, Lang: lang, HTML: string(body)})
	}

	// Both site-level files are held to the same per-file limit as a page, and
	// to the total, so neither can be the one unbounded entry in an otherwise
	// bounded archive.
	readSiteEntry := func(f *zip.File, name string) ([]byte, error) {
		if f == nil {
			return nil, nil
		}
		if declared := f.UncompressedSize64; declared > maxFileBytes {
			return nil, fmt.Errorf("%s declares %d bytes, over the %d-byte limit", name, declared, limits.MaxFileBytes)
		}
		body, err := readCapped(f, limits.MaxFileBytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		total += int64(len(body))
		if total > limits.MaxTotalBytes {
			return nil, fmt.Errorf("archive expands past the %d-byte total limit", limits.MaxTotalBytes)
		}
		return body, nil
	}

	sitemap, err := readSiteEntry(sitemapEntry, SitemapName)
	if err != nil {
		return Site{}, err
	}
	robots, err := readSiteEntry(robotsEntry, RobotsName)
	if err != nil {
		return Site{}, err
	}
	return Site{Targets: targets, Sitemap: sitemap, Robots: robots}, nil
}

// readCapped decompresses one entry, refusing at limit+1 bytes.
//
// Reading one byte past the limit is what distinguishes "this file is exactly
// at the limit" from "this file is larger and was silently truncated". A
// truncated page would be audited as if it were complete and reported as
// missing every tag after the cut.
func readCapped(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("decompresses past the %d-byte page limit", limit)
	}
	return body, nil
}

// safeRel normalises an archive entry name and reports whether it stays inside
// the archive root.
func safeRel(name string) (string, bool) {
	// Windows-built archives use backslashes, which are a legal character in a
	// POSIX filename — so a "..\\.." entry survives path.Clean untouched unless
	// separators are normalised first.
	n := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(n, "/") || strings.Contains(n, "://") {
		return "", false
	}
	// A drive-relative Windows path ("C:/x") is neither relative nor inside.
	if len(n) > 1 && n[1] == ':' {
		return "", false
	}
	n = path.Clean(n)
	if n == "." || n == ".." || strings.HasPrefix(n, "../") {
		return "", false
	}
	return n, true
}

// InferLangs guesses the language subtrees from the shape of the page set.
//
// The compiler knows its languages from site data. A zip from a stranger does
// not come with that, and getting it wrong in either direction is visible: a
// tree read as single-language makes every translation look like a duplicate
// route, and a directory wrongly read as a language strips a real path segment
// off every route under it.
//
// The signal used is conservative — a top-level directory whose name is a
// plausible language tag, where at least two such directories exist, or one
// exists alongside pages at the root. A single "en/" with nothing beside it is
// treated as an ordinary directory, because a site whose every page lives under
// one language prefix behaves exactly like a site with a prefix.
func InferLangs(rels []string) []string {
	tops := map[string]bool{}
	rootPages := false
	for _, rel := range rels {
		if i := strings.IndexByte(rel, '/'); i > 0 {
			tops[rel[:i]] = true
		} else {
			rootPages = true
		}
	}
	var candidates []string
	for top := range tops {
		if looksLikeLangTag(top) {
			candidates = append(candidates, top)
		}
	}
	sort.Strings(candidates)
	if len(candidates) >= 2 || (len(candidates) == 1 && rootPages) {
		return candidates
	}
	return nil
}

// looksLikeLangTag accepts the two forms a site actually uses for a language
// directory: "pt" and "pt-br". It deliberately does not validate against the
// IANA registry — a site using "br" for Brazilian Portuguese is wrong about the
// tag but still organised by language, and the loader's job is to find the
// shape, not to grade it.
func looksLikeLangTag(s string) bool {
	base, region, hasRegion := strings.Cut(s, "-")
	if len(base) != 2 || !allLowerAlpha(base) {
		return false
	}
	if !hasRegion {
		return true
	}
	return len(region) == 2 && allAlpha(region)
}

func allLowerAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

func allAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

// split separates a page's language prefix from its route.
func split(rel string, langs []string) (lang, route string) {
	for _, l := range langs {
		if rel == l || strings.HasPrefix(rel, l+"/") {
			return l, routeOf(strings.TrimPrefix(strings.TrimPrefix(rel, l), "/"))
		}
	}
	return "", routeOf(rel)
}

// routeOf maps a file path to the public route that serves it.
//
// Both URL styles in this fleet are handled: "about/index.html" is served at
// "/about/" and "about.html" at "/about". They must not collapse to the same
// route, because a site that emits both has two pages competing for one URL —
// a real defect that a lossy mapping would hide by reporting one page twice.
func routeOf(rel string) string {
	switch {
	case rel == "index.html":
		return "/"
	case strings.HasSuffix(rel, "/index.html"):
		return "/" + strings.TrimSuffix(rel, "index.html")
	default:
		return "/" + strings.TrimSuffix(rel, ".html")
	}
}

func isHTML(p string) bool {
	l := strings.ToLower(p)
	return strings.HasSuffix(l, ".html") || strings.HasSuffix(l, ".htm")
}

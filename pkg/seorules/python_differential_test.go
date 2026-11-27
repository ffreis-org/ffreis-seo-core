// Differential test: this package against the Python it replaced.
//
// # Why this exists
//
// README.md claims pkg/seorules is behaviour-preserving with respect to five
// Python checkers, "everything else byte-for-byte equivalent in effect" apart
// from two named fixes. Nothing proved that. The Python lives as heredocs in
// ffreis-workflows-website's website-quality-seo.yml and is about to be
// deleted and replaced by `seo check`, so this is the only moment the claim
// can be tested: afterwards the baseline is unrecoverable.
//
// The baseline is archived verbatim in testdata/python-baseline (see its
// README for the source file, commit and line ranges). The corpus is real
// compiled output from the fleet's own websites, rebuilt by
// tools/corpus/regen.sh and described in testdata/corpus/MANIFEST.md.
//
// # How the two shapes are made comparable
//
// The Python prints one line per defect to stderr and exits non-zero; this
// package returns []outputcheck.Finding. Neither message set is stable or
// shared, so a textual diff would prove nothing. Both sides are therefore
// normalised to a multiset of
//
//	{page basename, defect family}
//
// and the multisets are compared per family. Three decisions make that
// comparison honest, and each is a place the comparison could have been
// rigged:
//
//  1. **Page identity is the file's basename, on both sides.** The Python
//     reports a page as `f.name` — the basename, never the path — so basename
//     is the finest identity it offers, and a corpus case with two
//     `index.html` files (the deployed multi-language tree has six) cannot be
//     keyed more finely than that. A *multiset* rather than a set is what
//     keeps those pages from collapsing into one. The Go side's basename is
//     reconstructed from Target.Lang and Target.Route by inverting
//     loader.routeOf, and the test fails if the reconstructed file is not on
//     disk, so the reconstruction cannot quietly mismatch.
//
//  2. **Defect families, not messages.** Each side's messages are mapped to a
//     family name by the tables below. A family exists wherever the two
//     implementations partition the same defect differently; every such
//     folding is named and justified at the family constant. The two that do
//     real work: the Python checks the canonical link in *two* of its five
//     steps and so reports one defect twice, and the Go splits "no og:image"
//     (a decision, scored as discretionary) from "og:image is relative" (a
//     defect) where the Python has one bucket.
//
//  3. **Equivalence is asserted for every family except the ones asserted to
//     diverge.** There is no catch-all tolerance: a family that is neither
//     equal nor a declared divergence fails the test.
//
// # What the two documented divergences actually do
//
// Both are asserted positively, and neither reproduces the way README.md
// describes it. The assertions below encode what was *observed*, each with a
// comment naming what the README predicted instead, so that a future fix to
// either side fails this test rather than passing silently. See
// TestPythonDifferentialJSONLDArrayCrashesPython,
// TestPythonDifferentialJSONLDGraphIsNotACrash and
// TestPythonDifferentialHreflangResolutionDiverges.
package seorules_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
)

// ───────────────────────────────────────────────────────── defect families ──

// A family is one defect as a reader would describe it, independent of which
// implementation found it and of how either one phrases it.
const (
	familyTitle         = "title-absent"
	familyDescription   = "meta-description-absent"
	familyRobots        = "meta-robots-absent"
	familyOGTitle       = "og-title-absent"
	familyOGDescription = "og-description-absent"

	// familyOGImage folds the Go's two og:image checks into the Python's one.
	//
	// 02-meta-completeness.py has a single `og:image` test —
	// `.startswith("http")` — which fails identically for an absent tag and a
	// relative one. pkg/seorules splits them on purpose: an absent preview
	// image needs a 1200x630 asset only the owner can make, so it is a
	// discretionary criterion that never moves the score, while a relative one
	// is a broken implementation of a decision already taken and is a defect.
	// The split is a scoring decision, not a detection difference, so folding
	// it here is what lets the comparison stay total. The two Go checks are
	// still asserted separately in this package's own unit tests.
	familyOGImage = "og-image-absent-or-relative"

	// familyCanonicalAbsentOrRelative folds four message shapes into one.
	//
	// The Python checks the canonical link TWICE: once in
	// 02-meta-completeness.py ("missing or relative canonical") and again in
	// 04-canonical.py ("missing canonical link" / "canonical is not
	// absolute"). One defective page therefore produces two or three lines
	// across the two steps for a single missing tag. The Go reports it once.
	// Per-page deduplication inside this family is what makes the counts
	// comparable; without it every real defect in the corpus would read as a
	// divergence, which is how a differential ends up being "adjusted" until
	// it agrees.
	familyCanonicalAbsentOrRelative = "canonical-absent-or-relative"
	familyCanonicalOffSite          = "canonical-off-site"

	familyJSONLDUnparseable  = "jsonld-unparseable"
	familyJSONLDContext      = "jsonld-context-not-schema-org"
	familyJSONLDType         = "jsonld-type-absent"
	familyJSONLDGraphNotList = "jsonld-graph-not-a-list"
	familyJSONLDNotObject    = "jsonld-not-object-or-list"

	familyHreflangNotAbsolute = "hreflang-href-not-absolute"
	familyHreflangNoXDefault  = "hreflang-x-default-absent"
	familyHreflangLangSet     = "hreflang-lang-set-inconsistent"

	// familyHreflangGraph is reciprocity: every way either side can say "this
	// alternate does not point back". The Go distinguishes three cases (the
	// target is off-corpus, the target carries no hreflang, the target does
	// not name this language) and the Python two; all are the same question.
	familyHreflangGraph = "hreflang-graph-not-reciprocal"

	// familySitemap* have no counterpart in pkg/seorules at all. See
	// TestPythonDifferentialSitemapHasNoGoEquivalent.
	familySitemapEmpty      = "sitemap-no-loc-elements"
	familySitemapLoc        = "sitemap-loc-not-absolute"
	familySitemapOffSite    = "sitemap-loc-off-site"
	familySitemapInvalidXML = "sitemap-invalid-xml"

	// familyPythonCrashed is not a defect in a page. It is the Python dying
	// with a traceback instead of reporting anything, which is the first
	// documented divergence.
	familyPythonCrashed = "PYTHON-CRASHED"
)

// declaredDivergences are the (family, case) pairs this test asserts
// positively somewhere else rather than asserting equal here. Everything else
// must match exactly.
//
// Scoping a divergence to the cases it was observed on, rather than excusing a
// whole family everywhere, is what stops the exclusion list from becoming the
// tolerance that swallows a real regression: the @graph false positive is
// excused on the one page in the fleet that has an @graph and nowhere else, so
// a missing-@type disagreement on any other page still fails.
var declaredDivergences = []struct {
	family string
	cases  []string // nil means every case
	why    string
}{
	{
		family: familyHreflangGraph,
		why: "documented divergence 2 (hreflang resolution), which is total — " +
			"see TestPythonDifferentialHreflangResolutionDiverges",
	},
	{
		family: familyJSONLDType,
		cases:  []string{"knowalchemy-graph"},
		why: "documented divergence 1, @graph half — " +
			"see TestPythonDifferentialJSONLDGraphIsNotACrash",
	},
	{
		family: familyPythonCrashed,
		cases:  []string{"jsonld-array-derived"},
		why: "documented divergence 1, array half — " +
			"see TestPythonDifferentialJSONLDArrayCrashesPython",
	},
	{
		family: familySitemapEmpty,
		why:    "no Go equivalent — see TestPythonDifferentialSitemapHasNoGoEquivalent",
	},
	{
		family: familySitemapLoc,
		why:    "no Go equivalent — see TestPythonDifferentialSitemapHasNoGoEquivalent",
	},
	{
		family: familySitemapOffSite,
		why:    "no Go equivalent — see TestPythonDifferentialSitemapHasNoGoEquivalent",
	},
	{
		family: familySitemapInvalidXML,
		why:    "no Go equivalent — see TestPythonDifferentialSitemapHasNoGoEquivalent",
	},
}

func declaredDivergence(caseName, family string) (string, bool) {
	for _, d := range declaredDivergences {
		if d.family != family {
			continue
		}
		if d.cases == nil {
			return d.why, true
		}
		for _, c := range d.cases {
			if c == caseName {
				return d.why, true
			}
		}
	}
	return "", false
}

// ──────────────────────────────────────────────── message → family mapping ──

type rule struct {
	// contains are substrings that must all appear in the message.
	contains []string
	family   string
}

// pythonRules map a line printed by one of the archived scripts onto a family.
// Order matters: the first rule whose substrings all match wins, so a narrower
// message must precede a broader one.
var pythonRules = []rule{
	// 01-structured-data.py
	{contains: []string{"invalid JSON-LD"}, family: familyJSONLDUnparseable},
	{contains: []string{"JSON-LD @context missing schema.org"}, family: familyJSONLDContext},
	{contains: []string{"JSON-LD missing @type"}, family: familyJSONLDType},
	// 02-meta-completeness.py
	{contains: []string{"empty or missing <title>"}, family: familyTitle},
	{contains: []string{"missing <meta name=description>"}, family: familyDescription},
	{contains: []string{"missing <meta name=robots>"}, family: familyRobots},
	{contains: []string{"missing or relative canonical"}, family: familyCanonicalAbsentOrRelative},
	{contains: []string{"missing og:title"}, family: familyOGTitle},
	{contains: []string{"missing og:description"}, family: familyOGDescription},
	{contains: []string{"missing or relative og:image"}, family: familyOGImage},
	// 03-hreflang-graph.py
	{contains: []string{"is not an absolute URL"}, family: familyHreflangNotAbsolute},
	{contains: []string{"missing x-default"}, family: familyHreflangNoXDefault},
	{contains: []string{"differs from"}, family: familyHreflangLangSet},
	{contains: []string{"has no hreflang entries"}, family: familyHreflangGraph},
	{contains: []string{"expected to reference back to"}, family: familyHreflangGraph},
	// 04-canonical.py
	{contains: []string{"missing canonical link"}, family: familyCanonicalAbsentOrRelative},
	{contains: []string{"canonical is not absolute"}, family: familyCanonicalAbsentOrRelative},
	{contains: []string{"does not start with base URL", "canonical"}, family: familyCanonicalOffSite},
	// 05-sitemap.py
	{contains: []string{"no <loc> elements found"}, family: familySitemapEmpty},
	{contains: []string{"non-absolute <loc>"}, family: familySitemapLoc},
	{contains: []string{"does not start with base URL", "<loc>"}, family: familySitemapOffSite},
	{contains: []string{"invalid XML"}, family: familySitemapInvalidXML},
}

// goRules map a seorules finding message onto a family.
var goRules = []rule{
	{contains: []string{`no <title>`}, family: familyTitle},
	{contains: []string{`no <meta name="description">`}, family: familyDescription},
	{contains: []string{`no <meta name="robots">`}, family: familyRobots},
	{contains: []string{"no og:title"}, family: familyOGTitle},
	{contains: []string{"no og:description"}, family: familyOGDescription},
	{contains: []string{"no og:image"}, family: familyOGImage},
	{contains: []string{"og:image", "is not an absolute URL"}, family: familyOGImage},
	{contains: []string{`no <link rel="canonical">`}, family: familyCanonicalAbsentOrRelative},
	{contains: []string{"canonical", "is not absolute"}, family: familyCanonicalAbsentOrRelative},
	{contains: []string{"canonical", "points outside"}, family: familyCanonicalOffSite},
	{contains: []string{"is empty", "JSON-LD"}, family: familyJSONLDUnparseable},
	{contains: []string{"is not valid JSON"}, family: familyJSONLDUnparseable},
	{contains: []string{"has no @context"}, family: familyJSONLDContext},
	{contains: []string{"declares @context"}, family: familyJSONLDContext},
	{contains: []string{"has no @type"}, family: familyJSONLDType},
	{contains: []string{"has an @graph that is not a list"}, family: familyJSONLDGraphNotList},
	{contains: []string{"is not a JSON object or list"}, family: familyJSONLDNotObject},
	{contains: []string{"hreflang", "which is not an absolute URL"}, family: familyHreflangNotAbsolute},
	{contains: []string{"has no x-default"}, family: familyHreflangNoXDefault},
	{contains: []string{"advertises languages"}, family: familyHreflangLangSet},
	{contains: []string{"was not found in the pages audited"}, family: familyHreflangGraph},
	{contains: []string{"declares no hreflang of its own"}, family: familyHreflangGraph},
	{contains: []string{"does not point back with hreflang"}, family: familyHreflangGraph},
}

func classify(rules []rule, message string) (string, bool) {
	for _, r := range rules {
		all := true
		for _, want := range r.contains {
			if !strings.Contains(message, want) {
				all = false
				break
			}
		}
		if all {
			return r.family, true
		}
	}
	return "", false
}

// ──────────────────────────────────────────────────────── normalised result ──

type defect struct {
	page   string // file basename, the finest identity the Python offers
	family string
}

// tally is a multiset of defects, keyed by family.
type tally map[string]map[defect]int

func (t tally) add(d defect) {
	if t[d.family] == nil {
		t[d.family] = map[defect]int{}
	}
	t[d.family][d]++
}

func (t tally) families() []string {
	out := make([]string, 0, len(t))
	for f := range t {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func (t tally) count(family string) int {
	n := 0
	for _, c := range t[family] {
		n += c
	}
	return n
}

func describe(set map[defect]int) string {
	if len(set) == 0 {
		return "(none)"
	}
	lines := make([]string, 0, len(set))
	for d, n := range set {
		lines = append(lines, fmt.Sprintf("%s×%d", d.page, n))
	}
	sort.Strings(lines)
	return strings.Join(lines, " ")
}

// ─────────────────────────────────────────────────────────── the Python side ──

var pythonScripts = []string{
	"01-structured-data.py",
	"02-meta-completeness.py",
	"03-hreflang-graph.py",
	"04-canonical.py",
	"05-sitemap.py",
}

type pythonRun struct {
	script   string
	exitCode int
	stdout   string
	stderr   string
}

func runPythonBaseline(t *testing.T, python, baselineDir, dist, baseURL string) []pythonRun {
	t.Helper()
	runs := make([]pythonRun, 0, len(pythonScripts))
	for _, script := range pythonScripts {
		cmd := exec.Command(python, filepath.Join(baselineDir, script)) //nolint:gosec // fixed archive path
		cmd.Env = append(os.Environ(), "DIST_PATH="+dist, "BASE_URL="+baseURL)
		var out, errb strings.Builder
		cmd.Stdout = &out
		cmd.Stderr = &errb
		err := cmd.Run()
		code := 0
		if err != nil {
			exitErr, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("running %s: %v", script, err)
			}
			code = exitErr.ExitCode()
		}
		runs = append(runs, pythonRun{
			script: script, exitCode: code,
			stdout: out.String(), stderr: errb.String(),
		})
	}
	return runs
}

// normalisePython turns the archived scripts' output into a tally.
//
// Findings go to stderr, one per line, as "<basename>: <message>" — except
// 05-sitemap.py, which has one subject and names no file, so its findings are
// attributed to "sitemap.xml". A traceback is recorded as familyPythonCrashed
// rather than as nothing, because "the step died" and "the step found no
// defect" are the two outcomes a differential most needs to tell apart.
func normalisePython(t *testing.T, runs []pythonRun) tally {
	t.Helper()
	got := tally{}
	for _, run := range runs {
		if strings.Contains(run.stderr, "Traceback (most recent call last)") {
			got.add(defect{page: run.script, family: familyPythonCrashed})
			continue
		}
		for _, line := range strings.Split(run.stderr, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.Contains(line, "skipping") {
				continue
			}
			page := "sitemap.xml"
			message := line
			if run.script != "05-sitemap.py" {
				idx := strings.Index(line, ": ")
				if idx < 0 {
					t.Fatalf("%s: unparsable finding line %q", run.script, line)
				}
				page, message = line[:idx], line[idx+2:]
			}
			family, ok := classify(pythonRules, message)
			if !ok {
				t.Fatalf("%s: no family for Python message %q — the "+
					"normalisation table is incomplete, which would make this "+
					"comparison silently partial", run.script, message)
			}
			got.add(defect{page: page, family: family})
		}
	}
	dedupeCanonical(got)
	return got
}

// dedupeCanonical collapses the Python's duplicate canonical reporting.
//
// 02-meta-completeness.py and 04-canonical.py both test the canonical link, so
// one missing tag yields two or three lines for the same page. The Go reports
// it once. Collapsing to one per page is the only way the two counts can be
// compared at all; it is done here, in the open, rather than by widening a
// tolerance somewhere.
func dedupeCanonical(t tally) {
	set := t[familyCanonicalAbsentOrRelative]
	for d := range set {
		set[d] = 1
	}
}

// ─────────────────────────────────────────────────────────────── the Go side ──

// normaliseGo runs this package's suite over the same directory and tallies
// the findings under the same page identity.
func normaliseGo(t *testing.T, dist, baseURL string) (tally, []outputcheck.Target) {
	t.Helper()
	targets, err := loader.FromDir(dist, loader.Options{})
	if err != nil {
		t.Fatalf("loading %s: %v", dist, err)
	}
	suite, err := seorules.Suite(seorules.Options{BaseURL: baseURL})
	if err != nil {
		t.Fatalf("building suite for %s: %v", baseURL, err)
	}
	basenames := map[string]string{}
	for _, target := range targets {
		rel := relPathOf(target)
		if _, err := os.Stat(filepath.Join(dist, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("reconstructed %q for lang=%q route=%q but it is not on "+
				"disk: the page-identity mapping this comparison joins on is "+
				"wrong (%v)", rel, target.Lang, target.Route, err)
		}
		basenames[target.Lang+"\x00"+target.Route] = path.Base(rel)
	}
	got := tally{}
	for _, f := range suite.Run(targets) {
		page, ok := basenames[f.Lang+"\x00"+f.Route]
		if !ok {
			t.Fatalf("finding for lang=%q route=%q matches no loaded target",
				f.Lang, f.Route)
		}
		family, ok := classify(goRules, f.Message)
		if !ok {
			t.Fatalf("no family for Go message %q (check %s) — the "+
				"normalisation table is incomplete, which would make this "+
				"comparison silently partial", f.Message, f.Check)
		}
		got.add(defect{page: page, family: family})
	}
	return got, targets
}

// relPathOf inverts loader.routeOf: the dist-relative file a Target was built
// from. The Python names a page by its basename and nothing else, so this is
// how a Go finding is given the same identity.
func relPathOf(t outputcheck.Target) string {
	route := strings.TrimPrefix(t.Route, "/")
	var rel string
	switch {
	case route == "":
		rel = "index.html"
	case strings.HasSuffix(route, "/"):
		rel = route + "index.html"
	default:
		rel = route + ".html"
	}
	if t.Lang != "" {
		rel = t.Lang + "/" + rel
	}
	return rel
}

// ───────────────────────────────────────────────────────────── the manifest ──

type corpusManifest struct {
	Cases map[string]struct {
		BaseURL string `json:"base_url"`
		Note    string `json:"note"`
	} `json:"cases"`
}

type differential struct {
	python      string
	baselineDir string
	corpusDir   string
	manifest    corpusManifest
}

// setUp finds python3, the archive and the corpus, or skips with a reason.
//
// Skipping is the dangerous outcome, so the reason always names what is
// missing and where it was looked for. A differential that quietly becomes a
// no-op in CI is worse than no differential: the claim it was written to test
// still reads as tested.
func setUp(t *testing.T) differential {
	t.Helper()

	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skipf("SKIPPING the Python differential: python3 is not on PATH (%v). "+
			"pkg/seorules is a port of five Python checkers and nothing else "+
			"verifies the port; install python3 to run it.", err)
	}

	root := repoRoot(t)
	baselineDir := filepath.Join(root, "testdata", "python-baseline")
	for _, script := range pythonScripts {
		if _, err := os.Stat(filepath.Join(baselineDir, script)); err != nil {
			t.Skipf("SKIPPING the Python differential: the archived baseline "+
				"%s is missing from %s (%v). Restore it with "+
				"tools/python-baseline/extract.py --write.", script, baselineDir, err)
		}
	}

	corpusDir := filepath.Join(root, "testdata", "corpus")
	raw, err := os.ReadFile(filepath.Join(corpusDir, "manifest.json"))
	if err != nil {
		t.Skipf("SKIPPING the Python differential: %s has no manifest.json "+
			"(%v). Rebuild the corpus with tools/corpus/regen.sh.", corpusDir, err)
	}
	var manifest corpusManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("corpus manifest is not readable: %v", err)
	}
	if len(manifest.Cases) == 0 {
		t.Fatalf("corpus manifest lists no cases")
	}
	return differential{
		python: python, baselineDir: baselineDir,
		corpusDir: corpusDir, manifest: manifest,
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// go test runs in the package directory: pkg/seorules.
	return filepath.Dir(filepath.Dir(wd))
}

// compare runs both implementations over one case.
func (d differential) compare(t *testing.T, name string) (py, gotGo tally) {
	t.Helper()
	spec, ok := d.manifest.Cases[name]
	if !ok {
		t.Fatalf("corpus case %q is not in the manifest", name)
	}
	dist := filepath.Join(d.corpusDir, name)
	runs := runPythonBaseline(t, d.python, d.baselineDir, dist, spec.BaseURL)
	py = normalisePython(t, runs)
	gotGo, _ = normaliseGo(t, dist, spec.BaseURL)
	return py, gotGo
}

func caseNames(m corpusManifest) []string {
	out := make([]string, 0, len(m.Cases))
	for name := range m.Cases {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ───────────────────────────────────────────────────────── the equivalence ──

// TestPythonDifferentialEquivalence is the claim README.md makes: everything
// except the two documented divergences is equivalent in effect.
//
// It asserts that per corpus case and per defect family, the two
// implementations find the same defects on the same pages, the same number of
// times — for every family that is not listed in divergentFamilies. A family
// that appears on one side only and is not declared divergent fails here, and
// that is the point: an undocumented behaviour change in the port is exactly
// what this test exists to surface.
func TestPythonDifferentialEquivalence(t *testing.T) {
	d := setUp(t)
	for _, name := range caseNames(d.manifest) {
		t.Run(name, func(t *testing.T) {
			py, gotGo := d.compare(t, name)
			seen := map[string]bool{}
			for _, f := range append(py.families(), gotGo.families()...) {
				if seen[f] {
					continue
				}
				seen[f] = true
				if why, divergent := declaredDivergence(name, f); divergent {
					t.Logf("family %s: not compared — %s (python=%d go=%d)",
						f, why, py.count(f), gotGo.count(f))
					continue
				}
				if !sameMultiset(py[f], gotGo[f]) {
					t.Errorf("family %s diverges and is not a documented divergence\n"+
						"  python: %s\n  go:     %s\n"+
						"Report this rather than changing either side to agree.",
						f, describe(py[f]), describe(gotGo[f]))
					continue
				}
				t.Logf("family %s: equivalent (%d defect(s))", f, py.count(f))
			}
		})
	}
}

func sameMultiset(a, b map[defect]int) bool {
	if len(a) != len(b) {
		return false
	}
	for d, n := range a {
		if b[d] != n {
			return false
		}
	}
	return true
}

// ─────────────────────────────────── documented divergence 1: JSON-LD shapes ──

// TestPythonDifferentialJSONLDArrayCrashesPython asserts the first half of the
// first documented divergence, and it reproduces exactly as README.md
// describes: the array form of JSON-LD makes the Python raise AttributeError
// and fail the workflow step with a traceback instead of a finding, because
// 01-structured-data.py calls `.get("@context")` on the parsed value, which a
// list does not have.
//
// The corpus case is derived rather than compiled, and that is a finding in
// itself: **no site in this fleet emits the array form.** Every page declares
// each entity in its own <script type="application/ld+json">, so the crash
// README.md cites as a reason the port was worth doing has never actually
// fired on the fleet's own output. See testdata/corpus/MANIFEST.md.
func TestPythonDifferentialJSONLDArrayCrashesPython(t *testing.T) {
	d := setUp(t)
	const name = "jsonld-array-derived"
	py, gotGo := d.compare(t, name)

	if py.count(familyPythonCrashed) == 0 {
		t.Errorf("the array form of JSON-LD no longer crashes the Python baseline. "+
			"README.md's first documented divergence rests on that crash; if it "+
			"does not reproduce, the README's account of why the port was worth "+
			"doing is wrong. Python tally: %v", py)
	}
	for _, f := range py.families() {
		if f != familyPythonCrashed {
			t.Errorf("the crashing step still reported %s findings; the archived "+
				"script exits on the traceback, so this should be unreachable", f)
		}
	}
	// The Go reads all three legal shapes. This page's array holds a valid
	// Organization and a valid WebSite, so the right answer is no finding at
	// all — not a different finding.
	if n := gotGo.count(familyJSONLDType) + gotGo.count(familyJSONLDContext) +
		gotGo.count(familyJSONLDUnparseable) + gotGo.count(familyJSONLDNotObject); n != 0 {
		t.Errorf("Go reported %d structured-data finding(s) on a valid array-form "+
			"page; it is supposed to walk the array: %v", n, gotGo)
	}
	t.Logf("python crashed (%s), go produced no structured-data finding — "+
		"divergence 1 (array) reproduces", describe(py[familyPythonCrashed]))
}

// TestPythonDifferentialJSONLDGraphIsNotACrash records that the other half of
// the first documented divergence does NOT reproduce as described.
//
// README.md says of the array form's AttributeError: "`@graph` had the same
// problem." It does not. An `@graph` document is a JSON *object*, so
// `.get("@context")` is perfectly valid on it and the Python does not crash.
// What it does instead is report a defect that is not there: the wrapper
// carries `@context` and `@graph` and, by design, no top-level `@type`, so
// `if "@type" not in obj` fires and the step fails with
// "index.html: JSON-LD missing @type" on a correctly built page.
//
// So the port did fix a real bug here — a false positive that failed the SEO
// gate on every build of knowalchemy-website — but not the bug the README
// names, and the two have different consequences: a traceback is obviously a
// tooling failure, while "missing @type" reads as a site defect and sends the
// owner to change a page that was right.
//
// The corpus case is the only real @graph in the fleet's compiled output.
func TestPythonDifferentialJSONLDGraphIsNotACrash(t *testing.T) {
	d := setUp(t)
	const name = "knowalchemy-graph"
	py, gotGo := d.compare(t, name)

	if py.count(familyPythonCrashed) != 0 {
		t.Errorf("the @graph form crashed the Python baseline. That is what "+
			"README.md predicts, and it is not what was observed when this test "+
			"was written — the observation was a spurious 'missing @type'. "+
			"Re-check the README's account before trusting either. tally: %v", py)
	}
	if py.count(familyJSONLDType) == 0 {
		t.Errorf("the Python no longer reports a spurious 'JSON-LD missing @type' "+
			"on a valid @graph page. That false positive is the actual first "+
			"documented divergence on this shape; if it is gone, the port's "+
			"justification needs restating. tally: %v", py)
	}
	if n := gotGo.count(familyJSONLDType); n != 0 {
		t.Errorf("Go reported %d missing-@type finding(s) on a valid @graph page; "+
			"the wrapper has no @type by design and the typed nodes are inside "+
			"it: %s", n, describe(gotGo[familyJSONLDType]))
	}
	t.Logf("python reported %s; go reported none — divergence 1 (@graph) "+
		"reproduces as a FALSE POSITIVE, not as the crash README.md describes",
		describe(py[familyJSONLDType]))
}

// ────────────────────────────────── documented divergence 2: hreflang graph ──

// TestPythonDifferentialHreflangResolutionDiverges asserts the second
// documented divergence — and asserts it in the direction it was observed in,
// which is the opposite of the one README.md claims.
//
// README.md: "hreflang reciprocity depended on URL style. It resolved an href
// back to a *file* by trying three candidate paths, so a clean-URL site had
// much of its graph silently skipped. Resolution is now by route."
//
// What the corpus shows:
//
//   - On `ffreis-deployed-clean` — a real two-language clean-URL tree, the
//     shape ffreis-website-deployer actually ships — the Python resolves every
//     alternate (`href_to_local`'s first candidate, `<rel>/index.html`, is
//     exactly a clean URL's file) and reports nothing, correctly. The Go
//     resolves none of them and reports every alternate as "on this site but
//     was not found in the pages audited".
//
//   - On `ffreis-flat` — the shape the SEO workflow gates, where hrefs carry
//     `.html` — the Python skips every alternate, because the hrefs also carry
//     a language prefix (`/en/404.html`) that a single-language build does not
//     contain. The Go reports all of them as unaudited.
//
// The Go's route resolution is the half that breaks. `normalizeRoute` strips a
// trailing `/index.html` but never a bare `.html`, so an href ending in
// `.html` cannot match a Target whose Route the loader already stripped it
// from; and `routeOf` keeps the language prefix the loader removes from
// Target.Route, so in any multi-language tree the two identities can never
// meet. This package's own hreflang unit tests do not catch it because they
// construct Targets by hand with the language prefix left in the Route
// (`target("/pt/pricing/", "pt", ...)`), which is not what loader.FromDir
// produces.
//
// That is reported, not fixed. The assertion below pins the observed direction
// so that a change on either side fails this test and forces the note above to
// be rewritten rather than quietly invalidated.
func TestPythonDifferentialHreflangResolutionDiverges(t *testing.T) {
	d := setUp(t)
	for _, name := range []string{"ffreis-deployed-clean", "ffreis-flat"} {
		t.Run(name, func(t *testing.T) {
			py, gotGo := d.compare(t, name)
			pyN := py.count(familyHreflangGraph)
			goN := gotGo.count(familyHreflangGraph)

			if pyN == goN {
				t.Errorf("hreflang reciprocity agrees on %s (both %d). The second "+
					"documented divergence does not reproduce here; the README's "+
					"account needs re-checking rather than this test relaxing.",
					name, pyN)
				return
			}
			if goN <= pyN {
				t.Errorf("on %s the Python reported MORE reciprocity defects than "+
					"the Go (python=%d go=%d). That is the direction README.md "+
					"predicts and the opposite of what was observed when this test "+
					"was written. Re-read the note on this test before changing "+
					"anything.", name, pyN, goN)
				return
			}
			t.Logf("%s: python=%d go=%d reciprocity defect(s) — the Go reports "+
				"alternates as unaudited that the Python resolves or skips; "+
				"README.md predicts the reverse", name, pyN, goN)
		})
	}
}

// TestPythonDifferentialHreflangNonGraphChecksAgree keeps the divergence
// honest by bounding it.
//
// Only *resolution* diverges. The other three things 03-hreflang-graph.py
// asserts — that every href is absolute, that the set carries x-default, that
// every annotated page advertises the same language set — are computed from a
// page's own tags and must match exactly. If they did not, "the divergence is
// in resolution" would be an unsupported claim about a checker that differs
// everywhere.
func TestPythonDifferentialHreflangNonGraphChecksAgree(t *testing.T) {
	d := setUp(t)
	families := []string{
		familyHreflangNotAbsolute,
		familyHreflangNoXDefault,
		familyHreflangLangSet,
	}
	for _, name := range caseNames(d.manifest) {
		t.Run(name, func(t *testing.T) {
			py, gotGo := d.compare(t, name)
			for _, f := range families {
				if !sameMultiset(py[f], gotGo[f]) {
					t.Errorf("family %s diverges on %s\n  python: %s\n  go:     %s",
						f, name, describe(py[f]), describe(gotGo[f]))
				}
			}
		})
	}
}

// ────────────────────────────────────────────── a gap the port did not fill ──

// TestPythonDifferentialSitemapHasNoGoEquivalent records that the fifth Python
// checker has no counterpart in pkg/seorules.
//
// 05-sitemap.py asserts three things about dist/sitemap.xml: that it parses as
// XML, that it holds at least one <loc>, and that every <loc> is absolute and
// under the base URL. seorules.Suite registers five checks — meta_complete,
// canonical_belongs_to_site, jsonld_valid, social_preview_asset,
// hreflang_reciprocal — and none of them reads a sitemap. pkg/sitemap
// *generates* sitemaps; pkg/conventions has a clean-URL rule that happens to
// read <loc> entries, but that is a different assertion, is opt-in per site
// through conventions.yaml, and is not in the audit suite.
//
// README.md's table says the five Python checkers became pkg/seorules. Four
// did. Replacing the heredocs with `seo check` as it stands would drop the
// fifth without anything saying so, which is the kind of silent coverage loss
// a differential is for.
//
// This is asserted rather than described so that it cannot rot: the day a
// sitemap check is added, this test fails and the note gets rewritten.
func TestPythonDifferentialSitemapHasNoGoEquivalent(t *testing.T) {
	// setUp's skip applies here too: without the archive there is nothing to
	// claim an unported checker against.
	setUp(t)
	suite, err := seorules.Suite(seorules.Options{BaseURL: "https://example.com"})
	if err != nil {
		t.Fatalf("building suite: %v", err)
	}
	var names []string
	for _, r := range suite.Rules {
		for _, c := range r.Checks {
			names = append(names, c.Name())
		}
	}
	for _, c := range suite.Corpus {
		names = append(names, c.Name())
	}
	sort.Strings(names)
	for _, n := range names {
		if strings.Contains(n, "sitemap") {
			t.Fatalf("seorules now has a sitemap check (%q). The Python baseline's "+
				"fifth checker finally has a counterpart — update this test and "+
				"the note on it, and add the sitemap families to the equivalence "+
				"comparison.", n)
		}
	}
	t.Logf("seorules checks: %s — none reads a sitemap, so 05-sitemap.py's "+
		"three assertions are unported", strings.Join(names, ", "))
}

// ───────────────────────────────────────────────────── corpus sanity guards ──

// TestPythonDifferentialCoversEveryCorpusCase stops the corpus and the
// differential from drifting apart.
//
// A case added to testdata/corpus that no test loads is a fixture that proves
// nothing, and the shape it was added for goes unverified while the corpus
// looks bigger. TestPythonDifferentialEquivalence iterates the manifest, so
// this asserts the manifest and the directory agree.
func TestPythonDifferentialCoversEveryCorpusCase(t *testing.T) {
	d := setUp(t)
	entries, err := os.ReadDir(d.corpusDir)
	if err != nil {
		t.Fatalf("reading %s: %v", d.corpusDir, err)
	}
	onDisk := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			onDisk[e.Name()] = true
		}
	}
	for name := range d.manifest.Cases {
		if !onDisk[name] {
			t.Errorf("manifest names case %q but %s has no such directory",
				name, d.corpusDir)
		}
		delete(onDisk, name)
	}
	for name := range onDisk {
		t.Errorf("corpus directory %q is in no manifest entry, so no test runs "+
			"it; add it to CASES in tools/corpus/manifest.py or delete it", name)
	}
}

// TestPythonDifferentialEveryCorpusCaseLoads checks the cheap failure first.
//
// A corpus case the loader rejects, or one whose pages the route
// reconstruction cannot find on disk, would make every other assertion about
// it vacuous. Running it as its own test means the failure names the cause.
func TestPythonDifferentialEveryCorpusCaseLoads(t *testing.T) {
	d := setUp(t)
	for _, name := range caseNames(d.manifest) {
		t.Run(name, func(t *testing.T) {
			spec := d.manifest.Cases[name]
			_, targets := normaliseGo(t, filepath.Join(d.corpusDir, name), spec.BaseURL)
			if len(targets) == 0 {
				t.Fatalf("case %q loaded no pages", name)
			}
			t.Logf("%d page(s), base %s", len(targets), spec.BaseURL)
		})
	}
}

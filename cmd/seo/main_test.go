package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/gate"
)

func goodPage() string {
	return `<!doctype html><html lang="en"><head>` +
		`<title>Home</title>` +
		`<meta name="description" content="A description.">` +
		`<meta name="robots" content="index,follow">` +
		`<meta property="og:title" content="Home">` +
		`<meta property="og:description" content="A description.">` +
		`<meta property="og:image" content="https://example.com/og.png">` +
		`<link rel="canonical" href="https://example.com/">` +
		`</head><body><main>hi</main></body></html>`
}

// noPreviewPage's only fault is discretionary: it is the page that separates
// the gate from a finding count.
func noPreviewPage() string {
	return strings.Replace(goodPage(),
		`<meta property="og:image" content="https://example.com/og.png">`, "", 1)
}

func barePage() string {
	return `<!doctype html><html><head><title>x</title></head><body></body></html>`
}

func siteDir(t *testing.T, pages map[string]string) string {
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

func writeZip(t *testing.T, path string, pages map[string]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	zw := zip.NewWriter(file)
	for name, body := range pages {
		w, err := zw.Create(name)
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
}

// invoke runs the CLI with captured output, which is the whole reason run()
// takes writers rather than reaching for os.Stdout.
func invoke(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// The four exit codes are a contract with CI: a workflow that cannot tell
// "this site has a defect" from "the audit could not run" reports a broken
// checkout as an SEO regression.
func TestExitCodes(t *testing.T) {
	clean := siteDir(t, map[string]string{"index.html": goodPage()})
	advisoryOnly := siteDir(t, map[string]string{"index.html": noPreviewPage()})
	broken := siteDir(t, map[string]string{"index.html": barePage()})
	noPages := siteDir(t, map[string]string{"src/main.go": "package main"})

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"clean site gates clean", []string{"check", "--dist", clean, "--base-url", "https://example.com"}, exitOK},
		{"defect fails the gate", []string{"check", "--dist", broken, "--base-url", "https://example.com"}, exitFindings},
		{"advisory alone does not fail the gate", []string{"check", "--dist", advisoryOnly, "--base-url", "https://example.com"}, exitOK},
		{"findings never gates", []string{"findings", "--dist", broken, "--base-url", "https://example.com"}, exitOK},
		{"no arguments", nil, exitUsage},
		{"unknown command", []string{"frobnicate"}, exitUsage},
		{"missing base-url", []string{"check", "--dist", clean}, exitUsage},
		{"missing source", []string{"check", "--base-url", "https://example.com"}, exitUsage},
		{"both sources", []string{"check", "--dist", clean, "--zip", "x.zip", "--base-url", "https://example.com"}, exitUsage},
		{"unknown flag", []string{"check", "--nope"}, exitUsage},
		{"unknown flag on checks", []string{"checks", "--nope"}, exitUsage},
		{"no pages found", []string{"findings", "--dist", noPages, "--base-url", "https://example.com"}, exitError},
		{"missing directory", []string{"findings", "--dist", "/nonexistent", "--base-url", "https://example.com"}, exitError},
		{"missing zip", []string{"findings", "--zip", "/nonexistent.zip", "--base-url", "https://example.com"}, exitError},
		{"help", []string{"--help"}, exitOK},
		{"checks", []string{"checks"}, exitOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _, _ := invoke(tc.args...); got != tc.want {
				t.Errorf("exit = %d, want %d", got, tc.want)
			}
		})
	}
}

// The scored surface moved to the private advisor and its CLI. If these ever
// resolve again, something has been copied back into a public repo.
func TestTheScoredCommandsAreGone(t *testing.T) {
	for _, name := range []string{"report", "criteria"} {
		code, _, stderr := invoke(name, "--base-url", "https://example.com")
		if code != exitUsage {
			t.Errorf("`seo %s` exited %d, want %d", name, code, exitUsage)
		}
		if !strings.Contains(stderr, "unknown command") {
			t.Errorf("`seo %s` stderr = %q", name, stderr)
		}
	}
}

// Pointing --dist at the source tree is the most common operator mistake, so
// the error has to say what to do rather than just report zero pages.
func TestNoPagesErrorExplainsItself(t *testing.T) {
	root := siteDir(t, map[string]string{"src/main.go": "package main"})
	_, _, stderr := invoke("findings", "--dist", root, "--base-url", "https://example.com")
	for _, want := range []string{"no HTML pages", "built output"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr is missing %q:\n%s", want, stderr)
		}
	}
}

func TestGateNamesTheDefectCount(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	code, stdout, _ := invoke("check", "--dist", root, "--base-url", "https://example.com")
	if code != exitFindings {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(stdout, "failing") {
		t.Errorf("gate output does not say it failed:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Blocking") {
		t.Errorf("gate output does not say which findings blocked:\n%s", stdout)
	}
}

// A discretionary finding must be printed and must not be counted as a defect,
// or the two classes are a distinction the operator never sees.
func TestAdvisoryFindingsArePrintedWithoutFailing(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": noPreviewPage()})
	code, stdout, _ := invoke("check", "--dist", root, "--base-url", "https://example.com")
	if code != exitOK {
		t.Fatalf("exit = %d, want %d:\n%s", code, exitOK, stdout)
	}
	if !strings.Contains(stdout, "Advisory") || !strings.Contains(stdout, "social_preview_asset") {
		t.Errorf("the advisory finding was not reported:\n%s", stdout)
	}
	if !strings.Contains(stdout, "No defects found in what was checked") {
		t.Errorf("a gate-clean site should say so:\n%s", stdout)
	}
}

func TestCleanSiteSaysSoExplicitly(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": goodPage()})
	_, stdout, _ := invoke("check", "--dist", root, "--base-url", "https://example.com")
	if !strings.Contains(stdout, "No defects found in what was checked") {
		t.Errorf("a clean site should say what was checked, not just exit 0:\n%s", stdout)
	}
	// "nothing was checked" and "everything checked passed" must not look the
	// same, so the skipped checks are named.
	if !strings.Contains(stdout, "Not assessed") {
		t.Errorf("skipped checks were not surfaced:\n%s", stdout)
	}
	for _, want := range []string{"hreflang_reciprocal", "jsonld_valid"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output does not name %q as unassessed:\n%s", want, stdout)
		}
	}
}

// The JSON is the cross-repo seam: the private scorer reads it instead of
// linking this library, so all three fields have to be there and Assessed has
// to be populated rather than left for the reader to infer.
func TestFindingsJSONIsTheCrossRepoContract(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	code, stdout, _ := invoke("findings", "--dist", root, "--base-url", "https://example.com", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	var result struct {
		Findings []struct {
			Check   string `json:"Check"`
			Route   string `json:"Route"`
			Message string `json:"Message"`
		} `json:"Findings"`
		Assessed     []string `json:"Assessed"`
		PagesAudited int      `json:"PagesAudited"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, stdout)
	}
	if result.PagesAudited != 1 {
		t.Errorf("PagesAudited = %d, want 1", result.PagesAudited)
	}
	if len(result.Findings) == 0 {
		t.Fatal("no findings for a bare page")
	}
	for _, f := range result.Findings {
		if f.Check == "" || f.Message == "" {
			t.Errorf("finding serialized without the fields a scorer needs: %+v", f)
		}
	}
	if len(result.Assessed) == 0 {
		t.Error("Assessed is empty — a scorer would have to infer applicability, which is the one thing it cannot do")
	}
	// A score is the private repo's business and must not appear here under
	// any name.
	var raw map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"Report", "Score", "Band", "Items", "Criteria", "CriteriaVersion", "Disclaimer"} {
		if _, present := raw[forbidden]; present {
			t.Errorf("the engine's output carries %q, which belongs to the advisor", forbidden)
		}
	}
}

func TestFindingsTextListsEachFindingWithItsClass(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	code, stdout, _ := invoke("findings", "--dist", root, "--base-url", "https://example.com")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"blocking", "advisory", "meta_complete", "page(s) audited"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("findings output is missing %q:\n%s", want, stdout)
		}
	}
}

func TestFindingsOnACleanSiteSaysThereAreNone(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": goodPage()})
	_, stdout, _ := invoke("findings", "--dist", root, "--base-url", "https://example.com")
	if !strings.Contains(stdout, "No findings in what was checked") {
		t.Errorf("output does not distinguish a clean site:\n%s", stdout)
	}
}

// `seo checks` is the public analogue of the old `seo criteria`, and like it,
// printing validates the shipped policy.
func TestChecksPrintsAndValidates(t *testing.T) {
	code, stdout, _ := invoke("checks")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{
		"meta_complete", "canonical_belongs_to_site", "jsonld_valid",
		"hreflang_reciprocal", "social_preview_asset", "blocking", "advisory",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("checks output is missing %q:\n%s", want, stdout)
		}
	}
}

func TestChecksJSON(t *testing.T) {
	code, stdout, _ := invoke("checks", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	var rows []checkLine
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, stdout)
	}
	// Checked against the policy rather than against a count. The count is
	// already pinned in pkg/gate, where the mapping itself lives; what this
	// command has to get right is reproducing it faithfully, and a second
	// hardcoded total here only ever meant two edits for one change.
	policy := gate.Default()
	if len(rows) != len(policy.Classes) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(policy.Classes), rows)
	}
	for _, row := range rows {
		class, ok := policy.ClassOf(row.Check)
		if !ok {
			t.Errorf("printed %q, which the policy does not classify", row.Check)
			continue
		}
		if row.Class != class.String() {
			t.Errorf("check %q printed as %q, policy says %q", row.Check, row.Class, class)
		}
	}
}

func TestLangFlagIsHonoured(t *testing.T) {
	root := siteDir(t, map[string]string{
		"en/index.html": goodPage(),
		"pt/index.html": goodPage(),
	})
	_, stdout, _ := invoke("findings", "--dist", root, "--base-url", "https://example.com",
		"--lang", "en,pt", "--json")
	var result struct {
		PagesAudited int `json:"PagesAudited"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if result.PagesAudited != 2 {
		t.Errorf("PagesAudited = %d, want 2", result.PagesAudited)
	}
}

func TestCheckCanAlsoEmitJSONWhileStillGating(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	code, stdout, _ := invoke("check", "--dist", root, "--base-url", "https://example.com", "--json")
	if code != exitFindings {
		t.Errorf("exit = %d, want %d — --json must not soften the gate", code, exitFindings)
	}
	var result struct {
		PagesAudited int `json:"PagesAudited"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, stdout)
	}
}

func TestZipIntakeWorksThroughTheCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "site.zip")
	writeZip(t, path, map[string]string{"index.html": goodPage()})
	code, stdout, stderr := invoke("check", "--zip", path, "--base-url", "https://example.com")
	if code != exitOK {
		t.Fatalf("exit = %d:\n%s\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "1 page(s) audited") {
		t.Errorf("zip intake audited nothing:\n%s", stdout)
	}
}

// The reader-facing prose is the product, and it now lives in another
// repository. No output path of this binary may carry a remedy.
func TestNoRemedyProseInAnyOutput(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	runs := [][]string{
		{"check", "--dist", root, "--base-url", "https://example.com"},
		{"findings", "--dist", root, "--base-url", "https://example.com"},
		{"findings", "--dist", root, "--base-url", "https://example.com", "--json"},
		{"checks"},
		{"checks", "--json"},
		{"--help"},
	}
	// Verbatim phrases from the advisor registry as it shipped at the split:
	// three Fix openers, every band label, the score's own format, and two
	// sentences of the disclaimer.
	leaks := []string{
		"Emit <link", "Give every page", "Add a 1200x630",
		"room for improvement", "/100",
		"does not measure your search rankings", "No outcome is promised",
	}
	for _, args := range runs {
		_, stdout, _ := invoke(args...)
		for _, leak := range leaks {
			if strings.Contains(stdout, leak) {
				t.Errorf("`seo %s` printed %q — scoring copy has regrown in the engine", strings.Join(args, " "), leak)
			}
		}
	}
}

// failWriter fails every write, standing in for a broken pipe or a full disk.
type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }

// A report that could not be written must not exit 0.
//
// The two output paths used to disagree: --json routed through encode() and
// returned exitError when a write failed, while the text path discarded every
// Fprint error — so an unwritable stdout produced "could not run" in JSON and a
// silent, truncated report with a success exit code in text. For a gate whose
// output IS the product, a CI log that lost the findings must not read as clean.
func TestLostReportIsNotSuccess(t *testing.T) {
	clean := siteDir(t, map[string]string{"index.html": goodPage()})
	broken := siteDir(t, map[string]string{"index.html": barePage()})
	oops := failWriter{err: os.ErrClosed}

	cases := []struct {
		name string
		args []string
	}{
		{"check text, clean", []string{"check", "--dist", clean, "--base-url", "https://example.com"}},
		{"check text, defect", []string{"check", "--dist", broken, "--base-url", "https://example.com"}},
		{"check json", []string{"check", "--dist", clean, "--base-url", "https://example.com", "--json"}},
		{"findings text, clean", []string{"findings", "--dist", clean, "--base-url", "https://example.com"}},
		{"findings text, findings", []string{"findings", "--dist", broken, "--base-url", "https://example.com"}},
		{"findings json", []string{"findings", "--dist", clean, "--base-url", "https://example.com", "--json"}},
		{"checks text", []string{"checks"}},
		{"checks json", []string{"checks", "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errOut bytes.Buffer
			if got := run(tc.args, oops, &errOut); got != exitError {
				t.Errorf("exit = %d, want %d (a lost report must not be reported as success)", got, exitError)
			}
			// The reason is reported on stderr, which is still writable.
			if !strings.Contains(errOut.String(), "seo: ") {
				t.Errorf("stderr = %q, want it to name the write failure", errOut.String())
			}
		})
	}
}

// A failing stderr must not change the exit code: escalating a failure to
// report a failure would turn a usage error into "could not run".
func TestUnwritableStderrDoesNotChangeTheExitCode(t *testing.T) {
	oops := failWriter{err: os.ErrClosed}
	var out bytes.Buffer
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"no arguments", nil, exitUsage},
		{"unknown command", []string{"frobnicate"}, exitUsage},
		{"missing base-url", []string{"check", "--dist", "."}, exitUsage},
		{"missing source", []string{"check", "--base-url", "https://example.com"}, exitUsage},
		{"missing directory", []string{"findings", "--dist", "/nonexistent", "--base-url", "https://example.com"}, exitError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := run(tc.args, &out, oops); got != tc.want {
				t.Errorf("exit = %d, want %d", got, tc.want)
			}
		})
	}
}

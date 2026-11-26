package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	broken := siteDir(t, map[string]string{"index.html": barePage()})
	noPages := siteDir(t, map[string]string{"src/main.go": "package main"})

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"clean site gates clean", []string{"check", "--dist", clean, "--base-url", "https://example.com"}, exitOK},
		{"defect fails the gate", []string{"check", "--dist", broken, "--base-url", "https://example.com"}, exitFindings},
		{"report never gates", []string{"report", "--dist", broken, "--base-url", "https://example.com"}, exitOK},
		{"no arguments", nil, exitUsage},
		{"unknown command", []string{"frobnicate"}, exitUsage},
		{"missing base-url", []string{"check", "--dist", clean}, exitUsage},
		{"missing source", []string{"check", "--base-url", "https://example.com"}, exitUsage},
		{"both sources", []string{"check", "--dist", clean, "--zip", "x.zip", "--base-url", "https://example.com"}, exitUsage},
		{"unknown flag", []string{"check", "--nope"}, exitUsage},
		{"no pages found", []string{"report", "--dist", noPages, "--base-url", "https://example.com"}, exitError},
		{"missing directory", []string{"report", "--dist", "/nonexistent", "--base-url", "https://example.com"}, exitError},
		{"missing zip", []string{"report", "--zip", "/nonexistent.zip", "--base-url", "https://example.com"}, exitError},
		{"help", []string{"--help"}, exitOK},
		{"criteria", []string{"criteria"}, exitOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _, _ := invoke(tc.args...); got != tc.want {
				t.Errorf("exit = %d, want %d", got, tc.want)
			}
		})
	}
}

// Pointing --dist at the source tree is the most common operator mistake, so
// the error has to say what to do rather than just report zero pages.
func TestNoPagesErrorExplainsItself(t *testing.T) {
	root := siteDir(t, map[string]string{"src/main.go": "package main"})
	_, _, stderr := invoke("report", "--dist", root, "--base-url", "https://example.com")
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
}

func TestCleanSiteSaysSoExplicitly(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": goodPage()})
	_, stdout, _ := invoke("report", "--dist", root, "--base-url", "https://example.com")
	if !strings.Contains(stdout, "No defects found in what was checked") {
		t.Errorf("a clean site should say what was checked, not just print a score:\n%s", stdout)
	}
	// "nothing was checked" and "everything checked passed" must not look the
	// same, so the skipped criteria are named.
	if !strings.Contains(stdout, "Not assessed") {
		t.Errorf("skipped criteria were not surfaced:\n%s", stdout)
	}
}

func TestJSONOutputIsParseable(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	_, stdout, _ := invoke("report", "--dist", root, "--base-url", "https://example.com", "--json")

	var report struct {
		CriteriaVersion string `json:"CriteriaVersion"`
		Score           int    `json:"Score"`
		Items           []struct {
			CriterionID string `json:"CriterionID"`
			Fix         string `json:"Fix"`
			AskPrompt   string `json:"AskPrompt"`
		} `json:"Items"`
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, stdout)
	}
	if report.CriteriaVersion == "" {
		t.Error("report does not cite its criteria version")
	}
	if len(report.Items) == 0 {
		t.Fatal("no items for a bare page")
	}
	for _, it := range report.Items {
		if it.Fix == "" || it.AskPrompt == "" {
			t.Errorf("item %q is missing paid-tier content in the full report", it.CriterionID)
		}
	}
}

// The free surface must not carry a remedy through any output path — that is
// the thing being sold.
func TestFreeJSONCarriesNoRemedy(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	_, stdout, _ := invoke("report", "--dist", root, "--base-url", "https://example.com", "--json", "--free")

	var raw map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, stdout)
	}
	for _, forbidden := range []string{"Items", "Discretionary", "Fix", "AskPrompt", "Examples", "NotAssessed"} {
		if _, present := raw[forbidden]; present {
			t.Errorf("the free report exposes %q", forbidden)
		}
	}
	for _, required := range []string{"Score", "Band", "Disclaimer", "Headlines", "ItemsWithheld"} {
		if _, present := raw[required]; !present {
			t.Errorf("the free report is missing %q", required)
		}
	}
	// Belt and braces: no Fix prose anywhere in the serialized bytes.
	for _, leak := range []string{"Emit <link", "Give every page", "Add a 1200x630"} {
		if strings.Contains(stdout, leak) {
			t.Errorf("a remedy leaked into the free JSON: %q", leak)
		}
	}
}

func TestFreeTextIncludesTheDisclaimer(t *testing.T) {
	root := siteDir(t, map[string]string{"index.html": barePage()})
	_, stdout, _ := invoke("report", "--dist", root, "--base-url", "https://example.com", "--free")
	// Whitespace is normalised because the output is line-wrapped for a
	// terminal, so a phrase the reader sees as one sentence can legitimately
	// straddle a newline.
	flat := strings.Join(strings.Fields(stdout), " ")
	for _, want := range []string{"does not measure your search rankings", "No outcome is promised"} {
		if !strings.Contains(flat, want) {
			t.Errorf("free output is missing %q:\n%s", want, stdout)
		}
	}
}

// `seo criteria` doubles as the one-command check that the shipped registry is
// sound, so it must actually validate rather than just print.
func TestCriteriaPrintsAndValidates(t *testing.T) {
	code, stdout, _ := invoke("criteria")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"canonical-self", "weight", "discretionary", "Bands:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("criteria output is missing %q:\n%s", want, stdout)
		}
	}
}

func TestCriteriaJSON(t *testing.T) {
	code, stdout, _ := invoke("criteria", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	var reg struct {
		Version  string `json:"Version"`
		Criteria []struct {
			ID    string `json:"ID"`
			Check string `json:"Check"`
		} `json:"Criteria"`
	}
	if err := json.Unmarshal([]byte(stdout), &reg); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	if reg.Version == "" || len(reg.Criteria) == 0 {
		t.Errorf("registry JSON is empty: %+v", reg)
	}
	for _, c := range reg.Criteria {
		if c.Check == "" {
			t.Errorf("criterion %q serialized without its check", c.ID)
		}
	}
}

func TestLangFlagIsHonoured(t *testing.T) {
	root := siteDir(t, map[string]string{
		"en/index.html": goodPage(),
		"pt/index.html": goodPage(),
	})
	_, stdout, _ := invoke("report", "--dist", root, "--base-url", "https://example.com",
		"--lang", "en,pt", "--json")
	var report struct {
		PagesAudited int `json:"PagesAudited"`
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatal(err)
	}
	if report.PagesAudited != 2 {
		t.Errorf("PagesAudited = %d, want 2", report.PagesAudited)
	}
}

func TestWrapKeepsEveryWord(t *testing.T) {
	in := "one two three four five six seven eight nine ten eleven twelve thirteen"
	got := wrap(in, 20)
	rejoined := strings.Join(strings.Fields(got), " ")
	if rejoined != in {
		t.Errorf("wrap lost or reordered words:\n%q\n%q", rejoined, in)
	}
	if !strings.Contains(got, "\n") {
		t.Error("wrap did not break a line longer than the width")
	}
	if wrap("", 20) != "" {
		t.Error("wrap of empty string should be empty")
	}
}

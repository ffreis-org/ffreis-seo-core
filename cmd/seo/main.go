// Command seo audits a built site and reports what to fix.
//
// It is the surface CI calls, and it replaces five Python heredocs that lived
// inside a reusable GitHub Actions workflow — where they could not be run
// locally, could not be tested, and had drifted into a second copy in a
// neighbouring workflow.
//
//	seo check  --dist dist --base-url https://example.com        # gate: exit 1 on a defect
//	seo report --dist dist --base-url https://example.com --json # the full report
//	seo report --zip site.zip --base-url https://example.com --free
//	seo criteria                                                 # the declared criteria
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/advisor"
	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seo"
)

// Exit codes are distinct so a CI step can tell "the site has a defect" from
// "the audit could not run". A workflow that treats both as failure reports a
// broken checkout as an SEO regression, which sends whoever reads it to the
// wrong place entirely.
const (
	exitOK       = 0
	exitFindings = 1
	exitUsage    = 2
	exitError    = 3
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "check":
		return doAudit(args[1:], stdout, stderr, true)
	case "report":
		return doAudit(args[1:], stdout, stderr, false)
	case "criteria":
		return doCriteria(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		usage(stdout)
		return exitOK
	default:
		fmt.Fprintf(stderr, "seo: unknown command %q\n\n", args[0])
		usage(stderr)
		return exitUsage
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `seo — audit a built static site

  seo check   --base-url URL (--dist DIR | --zip FILE) [flags]   gate; exit 1 on a defect
  seo report  --base-url URL (--dist DIR | --zip FILE) [flags]   the full report
  seo criteria [--json]                                          the declared criteria

Flags:
  --base-url URL   production origin; required (the canonical and hreflang
                   checks are meaningless without it, so they are not degraded)
  --dist DIR       built output directory
  --zip FILE       built output as a zip archive; never extracted
  --lang LANGS     comma-separated language subtrees; default: inferred
  --json           machine-readable output
  --free           the pre-payment surface: score, band and broad headlines only

Exit codes: 0 clean · 1 findings · 2 usage · 3 could not run
`)
}

type auditFlags struct {
	baseURL, dist, zipPath, langs string
	asJSON, free                  bool
}

func bindAudit(fs *flag.FlagSet, f *auditFlags) {
	fs.StringVar(&f.baseURL, "base-url", "", "production origin")
	fs.StringVar(&f.dist, "dist", "", "built output directory")
	fs.StringVar(&f.zipPath, "zip", "", "built output zip archive")
	fs.StringVar(&f.langs, "lang", "", "comma-separated language subtrees")
	fs.BoolVar(&f.asJSON, "json", false, "machine-readable output")
	fs.BoolVar(&f.free, "free", false, "pre-payment surface only")
}

func doAudit(args []string, stdout, stderr io.Writer, gate bool) int {
	name := "report"
	if gate {
		name = "check"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f auditFlags
	bindAudit(fs, &f)
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	switch {
	case f.baseURL == "":
		fmt.Fprintln(stderr, "seo: --base-url is required")
		return exitUsage
	case f.dist == "" && f.zipPath == "":
		fmt.Fprintln(stderr, "seo: one of --dist or --zip is required")
		return exitUsage
	case f.dist != "" && f.zipPath != "":
		fmt.Fprintln(stderr, "seo: --dist and --zip are mutually exclusive")
		return exitUsage
	}

	req := seo.Request{BaseURL: f.baseURL}
	if f.langs != "" {
		req.Langs = strings.Split(f.langs, ",")
	}

	result, err := auditOne(f, req)
	if err != nil {
		// A corpus with no pages is the most common operator mistake —
		// pointing at the source tree rather than the build — so it is named
		// as that rather than reported as a bare error.
		if errors.Is(err, loader.ErrNoPages) {
			fmt.Fprintf(stderr, "seo: %v\n", err)
			fmt.Fprintln(stderr, "      Point --dist at the built output (the directory holding index.html), not the source tree.")
			return exitError
		}
		fmt.Fprintf(stderr, "seo: %v\n", err)
		return exitError
	}

	if err := render(stdout, result, f, gate); err != nil {
		fmt.Fprintf(stderr, "seo: %v\n", err)
		return exitError
	}
	if gate && len(result.Report.Items) > 0 {
		return exitFindings
	}
	return exitOK
}

func auditOne(f auditFlags, req seo.Request) (seo.Result, error) {
	if f.zipPath != "" {
		file, err := os.Open(f.zipPath)
		if err != nil {
			return seo.Result{}, err
		}
		defer func() { _ = file.Close() }()
		info, err := file.Stat()
		if err != nil {
			return seo.Result{}, err
		}
		return seo.AuditZip(file, info.Size(), req)
	}
	return seo.AuditDir(f.dist, req)
}

func render(w io.Writer, result seo.Result, f auditFlags, gate bool) error {
	if f.asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if f.free {
			return enc.Encode(result.Report.Free())
		}
		return enc.Encode(result.Report)
	}
	if f.free {
		writeFree(w, result.Report.Free())
		return nil
	}
	writeFull(w, result, gate)
	return nil
}

func writeFree(w io.Writer, r advisor.FreeReport) {
	if r.Withheld {
		fmt.Fprintln(w, "Score: withheld")
		fmt.Fprintf(w, "%s\n\n", wrap(r.WithheldReason, 78))
	} else {
		fmt.Fprintf(w, "Score %d/100 — %s\n", r.Score, r.Band.Label)
		fmt.Fprintf(w, "%s\n\n", wrap(r.Band.Summary, 78))
	}
	fmt.Fprintf(w, "Based on %d page(s) and %d of %d criteria (criteria %s).\n\n",
		r.PagesAudited, r.CriteriaAssessed, r.CriteriaTotal, r.CriteriaVersion)
	for _, h := range r.Headlines {
		fmt.Fprintf(w, "  · %s (%d page(s))\n", h.Title, h.RoutesAffected)
		fmt.Fprintf(w, "    %s\n\n", wrap(h.Opportunity, 74))
	}
	if r.ItemsWithheld > 0 {
		fmt.Fprintf(w, "%d further recommendation(s), with fixes, in the full report.\n\n", r.ItemsWithheld)
	}
	fmt.Fprintf(w, "%s\n", wrap(r.Disclaimer, 78))
}

func writeFull(w io.Writer, result seo.Result, gate bool) {
	r := result.Report
	if r.Withheld {
		fmt.Fprintf(w, "Score: withheld  (criteria %s)\n", r.CriteriaVersion)
		fmt.Fprintf(w, "%s\n", wrap(r.WithheldReason, 78))
	} else {
		fmt.Fprintf(w, "Score %d/100 — %s  (%d of %d weight, %d criteria assessed, criteria %s)\n",
			r.Score, r.Band.Label, r.EarnedWeight, r.ApplicableWeight, r.CriteriaAssessed, r.CriteriaVersion)
	}
	fmt.Fprintf(w, "%d page(s) audited.\n", r.PagesAudited)

	// Surfaced rather than omitted: a reader who cannot see what was skipped
	// cannot tell a narrow audit from a clean one.
	if len(r.NotAssessed) > 0 {
		fmt.Fprintf(w, "Not assessed (nothing on this site exercised them): %s\n", strings.Join(r.NotAssessed, ", "))
	}
	if len(r.Unscored) > 0 {
		fmt.Fprintf(w, "WARNING: checks producing findings that no criterion scores: %s\n", strings.Join(r.Unscored, ", "))
	}
	fmt.Fprintln(w)

	if len(r.Items) == 0 {
		fmt.Fprintln(w, "No defects found in what was checked.")
	}
	for i, it := range r.Items {
		writeItem(w, i+1, it)
	}
	if len(r.Discretionary) > 0 {
		fmt.Fprintln(w, "\nYour call — these are judgements, not defects, and none affects the score:")
		for i, it := range r.Discretionary {
			writeItem(w, i+1, it)
		}
	}
	if gate && len(r.Items) > 0 {
		fmt.Fprintf(w, "\n%d defect(s) — failing.\n", len(r.Items))
	}
}

func writeItem(w io.Writer, n int, it advisor.Item) {
	fmt.Fprintf(w, "%d. %s  [%s, %d page(s)]\n", n, it.Title, it.CriterionID, it.RoutesAffected)
	fmt.Fprintf(w, "   Why it matters: %s\n", wrap(it.Opportunity, 74))
	fmt.Fprintf(w, "   Fix: %s\n", wrap(it.Fix, 74))
	for _, ex := range it.Examples {
		fmt.Fprintf(w, "   e.g. %s\n", wrap(ex, 74))
	}
	if len(it.Routes) > 0 {
		shown := it.Routes
		if len(shown) > 8 {
			shown = shown[:8]
		}
		fmt.Fprintf(w, "   Pages: %s", strings.Join(shown, " "))
		if it.RoutesAffected > len(shown) {
			fmt.Fprintf(w, " (+%d more)", it.RoutesAffected-len(shown))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w)
}

func doCriteria(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("criteria", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	reg := advisor.Default()
	// The command validates before printing, so `seo criteria` doubles as the
	// one-command check that the shipped registry is sound.
	if err := reg.Validate(); err != nil {
		fmt.Fprintf(stderr, "seo: %v\n", err)
		return exitError
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(reg); err != nil {
			fmt.Fprintf(stderr, "seo: %v\n", err)
			return exitError
		}
		return exitOK
	}
	fmt.Fprintf(stdout, "Criteria %s\n\n", reg.Version)
	for _, c := range reg.Criteria {
		fmt.Fprintf(stdout, "%-24s weight %-3d %s\n", c.ID, c.Weight, c.Kind)
		fmt.Fprintf(stdout, "  fed by check: %s\n", c.Check)
		fmt.Fprintf(stdout, "  %s\n\n", wrap(c.Title, 76))
	}
	fmt.Fprintln(stdout, "Bands:")
	for _, b := range reg.Bands {
		fmt.Fprintf(stdout, "  >= %.2f  %s\n", b.MinRatio, b.Label)
	}
	return exitOK
}

// wrap breaks text at width, indenting continuation lines to line up under the
// first. It exists because these strings are written as prose for a reader,
// and prose printed as one 400-column line is not read.
func wrap(s string, width int) string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return ""
	}
	var b strings.Builder
	lineLen := 0
	for i, word := range words {
		switch {
		case i == 0:
			b.WriteString(word)
			lineLen = len(word)
		case lineLen+1+len(word) > width:
			b.WriteString("\n     ")
			b.WriteString(word)
			lineLen = len(word)
		default:
			b.WriteByte(' ')
			b.WriteString(word)
			lineLen += 1 + len(word)
		}
	}
	return b.String()
}

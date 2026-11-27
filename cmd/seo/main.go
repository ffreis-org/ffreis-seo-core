// Command seo audits a built site and reports what to fix.
//
// It is the surface CI calls, and it replaces five Python heredocs that lived
// inside a reusable GitHub Actions workflow — where they could not be run
// locally, could not be tested, and had drifted into a second copy in a
// neighbouring workflow.
//
//	seo check    --dist dist --base-url https://example.com          # gate: exit 1 on a defect
//	seo findings --dist dist --base-url https://example.com --json   # every finding, machine-readable
//	seo checks                                                       # every check and its class
//
// There is no `seo report` and no `seo criteria`. A score, its weights, its
// bands and the prose a reader is sold live in the private
// ffreis-org/ffreis-seo-advisor, which has its own CLI; this binary reports
// measurements and the public blocking/advisory classification that decides a
// build. `seo findings --json` is the seam between the two: the scorer can read
// this command's output instead of linking the library.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/gate"
	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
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

// errWriter is the report surface: a writer that remembers its first write
// error so a long print path need not check every call, and is checked once at
// the end.
//
// This exists because the two output paths disagreed. `--json` routed through
// encode() and returned exitError when a write failed, while the text path
// called fmt.Fprint* and discarded every error — so the same broken pipe or
// full disk produced "could not run" in JSON and a silent, truncated report
// with an exit code of 0 in text. For a gate whose output IS the product, a CI
// log that lost the findings must not read as clean.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) printf(format string, a ...any) {
	if e.err != nil {
		return
	}
	_, e.err = fmt.Fprintf(e.w, format, a...)
}

func (e *errWriter) println(a ...any) {
	if e.err != nil {
		return
	}
	_, e.err = fmt.Fprintln(e.w, a...)
}

func (e *errWriter) print(a ...any) {
	if e.err != nil {
		return
	}
	_, e.err = fmt.Fprint(e.w, a...)
}

// flush reports a lost report as exitError, matching what the --json path has
// always done for the identical failure.
func (e *errWriter) flush(stderr io.Writer) int {
	if e.err != nil {
		warnf(stderr, "seo: %v\n", e.err)
		return exitError
	}
	return exitOK
}

// warnf and warnln write diagnostics to stderr.
//
// The error is dropped deliberately, and only here: failing to report a
// failure is not itself actionable, and escalating it would turn a usage
// message into a different exit code. Report surfaces use errWriter instead.
func warnf(w io.Writer, format string, a ...any) {
	_, _ = fmt.Fprintf(w, format, a...)
}

func warnln(w io.Writer, a ...any) {
	_, _ = fmt.Fprintln(w, a...)
}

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
		return doCheck(args[1:], stdout, stderr)
	case "findings":
		return doFindings(args[1:], stdout, stderr)
	case "checks":
		return doChecks(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		usage(stdout)
		return exitOK
	default:
		warnf(stderr, "seo: unknown command %q\n\n", args[0])
		usage(stderr)
		return exitUsage
	}
}

// usage goes to stdout for `--help` and to stderr beside an error. Either way
// it is a usage message rather than a report, so a failed write is dropped: an
// unwritable --help must still exit 0, and an unwritable usage error must still
// exit 2.
func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `seo — audit a built static site

  seo check    --base-url URL (--dist DIR | --zip FILE) [flags]   gate; exit 1 on a defect
  seo findings --base-url URL (--dist DIR | --zip FILE) [flags]   every finding, and what was assessed
  seo checks   [--json]                                           every check and its classification

Flags:
  --base-url URL   production origin; required (the canonical and hreflang
                   checks are meaningless without it, so they are not degraded)
  --dist DIR       built output directory
  --zip FILE       built output as a zip archive; never extracted
  --lang LANGS     comma-separated language subtrees; default: inferred
  --json           machine-readable output

A check is blocking (a defect with no reasonable alternative reading) or
advisory (a judgement the site's owner is entitled to make differently).
Only a blocking finding fails the gate; "seo checks" prints the whole policy.

Exit codes: 0 clean · 1 findings · 2 usage · 3 could not run
`)
}

type auditFlags struct {
	baseURL, dist, zipPath, langs string
	asJSON                        bool
}

// loadFlagsAndAudit parses one of the two audit commands and runs it.
//
// The returned code is exitOK when the result is usable; any other value is
// final and the caller returns it unchanged.
func loadFlagsAndAudit(name string, args []string, stderr io.Writer) (seo.Result, auditFlags, int) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f auditFlags
	fs.StringVar(&f.baseURL, "base-url", "", "production origin")
	fs.StringVar(&f.dist, "dist", "", "built output directory")
	fs.StringVar(&f.zipPath, "zip", "", "built output zip archive")
	fs.StringVar(&f.langs, "lang", "", "comma-separated language subtrees")
	fs.BoolVar(&f.asJSON, "json", false, "machine-readable output")
	if err := fs.Parse(args); err != nil {
		return seo.Result{}, f, exitUsage
	}
	if code := checkFlags(f, stderr); code != exitOK {
		return seo.Result{}, f, code
	}

	req := seo.Request{BaseURL: f.baseURL}
	if f.langs != "" {
		req.Langs = strings.Split(f.langs, ",")
	}
	result, err := auditOne(f, req)
	if err != nil {
		return seo.Result{}, f, reportAuditError(err, stderr)
	}
	return result, f, exitOK
}

func checkFlags(f auditFlags, stderr io.Writer) int {
	switch {
	case f.baseURL == "":
		warnln(stderr, "seo: --base-url is required")
		return exitUsage
	case f.dist == "" && f.zipPath == "":
		warnln(stderr, "seo: one of --dist or --zip is required")
		return exitUsage
	case f.dist != "" && f.zipPath != "":
		warnln(stderr, "seo: --dist and --zip are mutually exclusive")
		return exitUsage
	}
	return exitOK
}

func reportAuditError(err error, stderr io.Writer) int {
	warnf(stderr, "seo: %v\n", err)
	// A corpus with no pages is the most common operator mistake — pointing at
	// the source tree rather than the build — so it is named as that rather
	// than reported as a bare error.
	if errors.Is(err, loader.ErrNoPages) {
		warnln(stderr, "      Point --dist at the built output (the directory holding index.html), not the source tree.")
	}
	return exitError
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

// doCheck is the gate. Its exit code is the product: a blocking finding fails
// the build, an advisory one is printed and does not.
func doCheck(args []string, stdout, stderr io.Writer) int {
	result, f, code := loadFlagsAndAudit("check", args, stderr)
	if code != exitOK {
		return code
	}
	verdict := gate.Default().Verdict(result.Findings)
	if f.asJSON {
		if err := encode(stdout, result); err != nil {
			warnf(stderr, "seo: %v\n", err)
			return exitError
		}
	} else {
		out := &errWriter{w: stdout}
		writeVerdict(out, result, verdict)
		if code := out.flush(stderr); code != exitOK {
			return code
		}
	}
	if verdict.Failed() {
		return exitFindings
	}
	return exitOK
}

// doFindings prints the whole result and never gates, so a scorer — or anyone
// looking at a site they do not control — can read the measurements without the
// exit code being an opinion about them.
func doFindings(args []string, stdout, stderr io.Writer) int {
	result, f, code := loadFlagsAndAudit("findings", args, stderr)
	if code != exitOK {
		return code
	}
	if f.asJSON {
		if err := encode(stdout, result); err != nil {
			warnf(stderr, "seo: %v\n", err)
			return exitError
		}
		return exitOK
	}
	out := &errWriter{w: stdout}
	writeCoverage(out, result)
	out.println()
	if len(result.Findings) == 0 {
		out.println("No findings in what was checked.")
		return out.flush(stderr)
	}
	policy := gate.Default()
	for _, finding := range result.Findings {
		class, ok := policy.ClassOf(finding.Check)
		label := class.String()
		if !ok {
			label = "unclassified"
		}
		out.printf("  %-12s %s\n", label, finding)
	}
	return out.flush(stderr)
}

func encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// writeCoverage prints what was audited and, crucially, what was not.
//
// A reader who cannot see which checks had nothing to judge cannot tell a
// narrow audit from a clean one, and the two are not the same claim. The
// unassessed list is derived from the policy rather than from the findings, for
// the same reason the library reports applicability instead of inferring it.
func writeCoverage(w *errWriter, result seo.Result) {
	w.printf("%d page(s) audited.\n", result.PagesAudited)
	known := gate.Default().Names()
	w.printf("Assessed %d of %d checks: %s\n",
		len(result.Assessed), len(known), join(result.Assessed))
	var skipped []string
	for _, name := range known {
		if !slices.Contains(result.Assessed, name) {
			skipped = append(skipped, name)
		}
	}
	if len(skipped) > 0 {
		w.printf("Not assessed (nothing on this site exercised them): %s\n", join(skipped))
	}
}

func writeVerdict(w *errWriter, result seo.Result, verdict gate.Verdict) {
	writeCoverage(w, result)
	w.println()

	writeGroup(w, "Blocking — these fail the build", verdict.Blocking)
	writeGroup(w, "Advisory — reported, and never fails the build", verdict.Advisory)
	if len(verdict.Unclassified) > 0 {
		w.printf("WARNING: findings from checks this binary's policy does not classify: %s\n",
			join(verdict.UnclassifiedChecks()))
		w.println("         They fail the build, because an unknown check is more likely a defect than a matter of taste.")
		writeGroup(w, "Unclassified", verdict.Unclassified)
	}

	if !verdict.Failed() {
		w.println("No defects found in what was checked.")
		return
	}
	w.printf("%d defect(s) — failing.\n", len(verdict.Blocking)+len(verdict.Unclassified))
}

func writeGroup(w *errWriter, title string, findings []outputcheck.Finding) {
	if len(findings) == 0 {
		return
	}
	w.printf("%s (%d):\n", title, len(findings))
	for _, finding := range findings {
		w.printf("  %s\n", finding)
	}
	w.println()
}

// checkLine is one row of `seo checks`.
//
// The policy is a map of named integers, which would serialize as numbers whose
// meaning lives only in this module's source. A list of explicit rows is also
// ordered, so two runs diff cleanly.
type checkLine struct {
	Check string
	Class string
}

func doChecks(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("checks", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	policy := gate.Default()
	// The command validates before printing, so `seo checks` doubles as the
	// one-command check that the shipped policy is sound.
	if err := policy.Validate(); err != nil {
		warnf(stderr, "seo: %v\n", err)
		return exitError
	}
	rows := make([]checkLine, 0, len(policy.Classes))
	for _, name := range policy.Names() {
		class, _ := policy.ClassOf(name)
		rows = append(rows, checkLine{Check: name, Class: class.String()})
	}
	if *asJSON {
		if err := encode(stdout, rows); err != nil {
			warnf(stderr, "seo: %v\n", err)
			return exitError
		}
		return exitOK
	}
	out := &errWriter{w: stdout}
	for _, row := range rows {
		out.printf("%-28s %s\n", row.Check, row.Class)
	}
	out.print(`
Blocking is a defect with no reasonable alternative reading. Advisory is a
judgement the site's owner is entitled to make differently: it is reported and
never fails the build. Scoring — weights, bands and what any of this is worth
— is not this binary's concern.
`)
	return out.flush(stderr)
}

func join(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

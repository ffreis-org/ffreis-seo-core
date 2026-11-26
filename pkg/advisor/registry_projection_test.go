package advisor

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The fleet's measurement standard says a report's sample gates and
// withheld-value states are "projections of that one registry — never
// hand-maintained per section". This Go package is the renderer; metrics.json
// is the registry. These tests are what makes the first a projection of the
// second rather than a second copy of it, which is the whole failure mode: two
// places declaring the same floor is how a surface comes to withhold at a
// different threshold than the one it documents.
//
// See .claude/workspace/reference/every-published-number-is-a-declared-metric.md.

type metricEntry struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Population  string   `json:"population"`
	Denominator string   `json:"denominator"`
	Baseline    string   `json:"baseline"`
	MinSample   *int     `json:"min_sample"`
	Coverage    []string `json:"coverage"`
	Seam        string   `json:"seam"`
}

type metricRegistry struct {
	Version int           `json:"version"`
	Metrics []metricEntry `json:"metrics"`
}

func loadMetricRegistry(t *testing.T) metricRegistry {
	t.Helper()
	path := filepath.Join("..", "..", "metrics", "metrics.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v — this package publishes a number, so the registry is not optional", path, err)
	}
	var reg metricRegistry
	if err := json.Unmarshal(raw, &reg); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return reg
}

func metricByName(t *testing.T, reg metricRegistry, name string) metricEntry {
	t.Helper()
	for _, m := range reg.Metrics {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("metrics.json declares no metric %q", name)
	return metricEntry{}
}

// The floor lives in one place. Change Default().MinSample without changing
// metrics.json and this fails — which is the point.
func TestScoreFloorMatchesTheDeclaredMinSample(t *testing.T) {
	score := metricByName(t, loadMetricRegistry(t), "seo_score")
	if score.MinSample == nil {
		t.Fatal("seo_score declares no min_sample, but it is a ratio — the validator requires one and so does the surface")
	}
	if got := Default().MinSample; got != *score.MinSample {
		t.Errorf("Default().MinSample = %d but metrics.json declares min_sample = %d — the code and the registry disagree about when the score is withheld",
			got, *score.MinSample)
	}
}

// A ratio must name what it is over, and that name must resolve. Published
// alongside the score as EarnedWeight/ApplicableWeight so a reader can check it.
func TestScoreDenominatorResolvesAndIsPublished(t *testing.T) {
	reg := loadMetricRegistry(t)
	score := metricByName(t, reg, "seo_score")
	if score.Denominator == "" {
		t.Fatal("seo_score names no denominator")
	}
	denom := metricByName(t, reg, score.Denominator) // fails if it does not resolve
	if denom.Kind != "count" {
		t.Errorf("denominator %q has kind %q, want count", denom.Name, denom.Kind)
	}

	// And the report must actually carry it, or "checkable" is a claim rather
	// than a property.
	r, err := Score(Default(), Input{Assessed: allAssessed, PagesAudited: 3})
	if err != nil {
		t.Fatal(err)
	}
	if r.ApplicableWeight == 0 {
		t.Error("report publishes no denominator")
	}
	if r.CriteriaAssessed == 0 {
		t.Error("report publishes no sample size — a share without its n invites \"out of what?\" and should answer it")
	}
}

// An artifact census is complete by construction, so a baseline would be
// meaningless. Asserted here as well as upstream because this registry is
// vendored against a branch, and a re-vendor must not quietly relax it.
func TestArtifactCensusMetricsCarryNoBaseline(t *testing.T) {
	for _, m := range loadMetricRegistry(t).Metrics {
		if m.Population != "artifact-census" {
			t.Errorf("metric %q has population %q — every number this package publishes describes submitted artifacts, not people", m.Name, m.Population)
		}
		if m.Baseline != "" {
			t.Errorf("metric %q carries baseline %q despite being complete by construction", m.Name, m.Baseline)
		}
	}
}

// coverageScenarios maps each declared coverage id to the Go test that produces
// it.
//
// Declared rather than derived, so that adding a coverage id to metrics.json
// forces a decision about what actually exercises it. "A number nothing
// exercises is a defect" — and a coverage list naming scenarios that do not
// exist is worse than an empty one, because it reads as covered.
var coverageScenarios = map[string]string{
	"audit-clean-site":                        "TestAuditDirOnACleanSite",
	"audit-bare-site":                         "TestAuditDirOnABareSite",
	"audit-zip-matches-dir":                   "TestAuditZipMatchesAuditDir",
	"audit-structured-data-only-when-present": "TestStructuredDataIsScoredOnlyWhenPresent",
	"audit-single-language-site":              "TestUnassessedCriteriaLeaveTheDenominator",
	"audit-nothing-assessed":                  "TestNothingAssessedWithholdsTheScore",
}

// TestEveryDeclaredCoverageIdHasAScenario closes the vacuous-coverage gap: it
// asserts both directions between metrics.json and the map above.
func TestEveryDeclaredCoverageIdHasAScenario(t *testing.T) {
	declared := map[string]bool{}
	for _, m := range loadMetricRegistry(t).Metrics {
		if len(m.Coverage) == 0 {
			t.Errorf("metric %q declares no coverage and no exception — nothing would notice it break", m.Name)
		}
		for _, id := range m.Coverage {
			declared[id] = true
			if _, ok := coverageScenarios[id]; !ok {
				t.Errorf("metric %q names coverage %q, which maps to no scenario — add it to coverageScenarios or stop claiming it", m.Name, id)
			}
		}
	}
	for id := range coverageScenarios {
		if !declared[id] {
			t.Errorf("scenario %q is mapped but no metric claims it — either declare it as coverage or drop the mapping", id)
		}
	}
}

// TestCoverageScenariosNameRealTests is the half that cannot be faked by
// editing two files consistently: every mapped name must be a test that this
// module really has. `go test -list` is the authority rather than a grep, so a
// renamed or deleted test is caught even if a stale string still matches
// somewhere in a comment.
func TestCoverageScenariosNameRealTests(t *testing.T) {
	if testing.Short() {
		t.Skip("shells out to `go test -list`")
	}
	cmd := exec.Command("go", "test", "-list", ".*",
		"github.com/ffreis-org/ffreis-seo-core/pkg/seo",
		"github.com/ffreis-org/ffreis-seo-core/pkg/advisor")
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test -list failed: %v\n%s", err, out)
	}
	present := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if name := strings.TrimSpace(line); strings.HasPrefix(name, "Test") {
			present[name] = true
		}
	}
	if len(present) == 0 {
		t.Fatalf("listed no tests at all — the probe is broken, which must be loud rather than permissive:\n%s", out)
	}
	for id, name := range coverageScenarios {
		if !present[name] {
			t.Errorf("coverage %q maps to %q, which is not a test in this module", id, name)
		}
	}
}

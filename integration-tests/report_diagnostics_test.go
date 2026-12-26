package integration_tests

import (
	"os"
	"strings"
	"testing"
	"time"
)

// testStrategy is the canonical strategy name used across the diagnostics
// tests (goconst: one literal, one place).
const testStrategy = "SleepBackoff"

// postP2FixtureResult builds a TestResult whose metrics come from the
// committed post-Phase-2 fixture — the deterministic input for render tests.
func postP2FixtureResult(t *testing.T) TestResult {
	t.Helper()
	m, err := ParseOutput(loadFixture(t, "ring-post-p2.log"))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	return TestResult{
		TestCase:   TestCase{ID: "post-p2", Name: "Post P2 fixture", Strategy: testStrategy, Producers: 4, Rate: 10},
		Metrics:    m,
		Validation: Validate(TestCase{Producers: 4, Rate: 10}, m, DefaultValidationConfig()),
	}
}

// TestReportRendersDiagnostics pins D3.3: the integration report gains a
// Diagnostics column (p99 + classification) and a per-case diagnostics row
// when the log carried a diagnostic block.
func TestReportRendersDiagnostics(t *testing.T) {
	tr := postP2FixtureResult(t)
	tr.Passed = tr.Validation.AllValid

	suite := NewTestSuiteResult("diag-render")
	suite.AddResult(tr)
	suite.Finish()

	reporter, err := NewHTMLReporter(t.TempDir())
	if err != nil {
		t.Fatalf("NewHTMLReporter: %v", err)
	}
	defer func() { _ = reporter.Close() }()

	path, err := reporter.GenerateReport(suite, nil)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	html, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	page := string(html)

	for _, want := range []string{
		"<th>Diagnostics</th>",
		"10.57 ms", // fixture p99 10569450 ns
		"casFail=0",
		"itemsP99=36",
		"gc=1/408580ns",
		// Phase 4: advisory classification + evidence render.
		"undetermined (none)",      // healthy fixture: not degraded
		"classification: achieved", // the not-degraded evidence line
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report missing %q", want)
		}
	}
}

// TestReportRendersWithoutDiagnostics pins the pre-P2 rendering: a result
// without diagnostics shows the em-dash, never an empty cell or a template
// error.
func TestReportRendersWithoutDiagnostics(t *testing.T) {
	m, err := ParseOutput(loadFixture(t, "ring-pre-p2.log"))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	tr := TestResult{
		TestCase:   TestCase{ID: "pre-p2", Name: "Pre P2 fixture", Strategy: testStrategy, Producers: 4, Rate: 10},
		Metrics:    m,
		Validation: Validate(TestCase{Producers: 4, Rate: 10}, m, DefaultValidationConfig()),
	}
	tr.Passed = tr.Validation.AllValid

	suite := NewTestSuiteResult("diag-render-nil")
	suite.AddResult(tr)
	suite.Finish()

	reporter, err := NewHTMLReporter(t.TempDir())
	if err != nil {
		t.Fatalf("NewHTMLReporter: %v", err)
	}
	defer func() { _ = reporter.Close() }()

	path, err := reporter.GenerateReport(suite, nil)
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	html, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	if !strings.Contains(string(html), ">—<") && !strings.Contains(string(html), ">— ") {
		t.Error("pre-P2 report should render the em-dash placeholder for diagnostics")
	}
	if !strings.Contains(string(html), "classification:") {
		t.Error("pre-P2 report should still render the classification evidence row")
	}
	if strings.Contains(string(html), "casFail=") {
		t.Error("pre-P2 report must not render a diagnostics detail row")
	}
	if !strings.Contains(string(html), "undetermined (none)") {
		t.Error("pre-P2 report should render the undetermined classification")
	}
}

// TestStrategyReportRendersP99 pins D3.3: both strategy report renderers
// carry the MaxP99 column, aggregating the worst observed p99 per group.
func TestStrategyReportRendersP99(t *testing.T) {
	result := &StrategyComparisonResult{
		StartTime: time.Now().Add(-time.Second),
		ByStrategy: map[string]*StrategyMetrics{
			testStrategy: {Strategy: testStrategy},
		},
		ByGOMAXPROCS: map[int]*StrategyMetrics{
			0: {GOMAXPROCS: 0},
		},
		Matrix: map[string]map[int]*StrategyMetrics{
			testStrategy: {0: {Strategy: testStrategy, GOMAXPROCS: 0}},
		},
	}

	good := postP2FixtureResult(t) // carries diagnostics, p99 = 10569450 ns
	updateStrategyMetrics(result.ByStrategy[testStrategy], good)
	updateStrategyMetrics(result.ByGOMAXPROCS[0], good)
	updateStrategyMetrics(result.Matrix[testStrategy][0], good)

	// A pre-P2 result contributes nothing diagnostic-wise.
	pre, err := ParseOutput(loadFixture(t, "ring-pre-p2.log"))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	preTR := TestResult{TestCase: good.TestCase, Metrics: pre}
	updateStrategyMetrics(result.ByStrategy[testStrategy], preTR)

	result.EndTime = time.Now()
	result.Duration = result.EndTime.Sub(result.StartTime)
	result.TestResults = []TestResult{good, preTR}

	if got := result.ByStrategy[testStrategy].DiagCount; got != 1 {
		t.Fatalf("DiagCount = %d, want 1 (pre-P2 result must not count)", got)
	}
	if got := result.ByStrategy[testStrategy].MaxLatencyP99Ns; got != 10569450 {
		t.Fatalf("MaxLatencyP99Ns = %d, want 10569450", got)
	}

	// Text report: MaxP99 column present with the fixture value.
	simple := GenerateSimpleStrategyReport(result)
	if !strings.Contains(simple, "MaxP99") || !strings.Contains(simple, "10.57 ms") {
		t.Errorf("simple report missing MaxP99 column/value:\n%s", simple)
	}

	// HTML report: column header and value present.
	htmlPath, err := GenerateStrategyComparisonReport(result, t.TempDir())
	if err != nil {
		t.Fatalf("GenerateStrategyComparisonReport: %v", err)
	}
	html, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	if !strings.Contains(string(html), "Max p99 Latency") || !strings.Contains(string(html), "10.57 ms") {
		t.Error("HTML strategy report missing p99 column/value")
	}
}

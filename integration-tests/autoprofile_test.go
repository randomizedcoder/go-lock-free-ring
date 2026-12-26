package integration_tests

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShouldAutoProfileBudget(t *testing.T) {
	healthy := TestResult{
		Validation: &ValidationResult{
			AllValid: true, ExpectedRate: 100, AchievedRate: 100,
		},
	}
	degraded := TestResult{
		Validation: &ValidationResult{
			AllValid: true, ExpectedRate: 100, AchievedRate: 50, // < 90%
		},
	}
	failed := TestResult{Validation: &ValidationResult{AllValid: false}}

	// Degradation trigger mirrors §7.4: validation failed, or achieved
	// < 90% of expected.
	if !shouldAutoProfile(0, degraded) {
		t.Error("degraded (rate) case should trigger")
	}
	if !shouldAutoProfile(0, failed) {
		t.Error("validation-failed case should trigger")
	}
	if shouldAutoProfile(0, healthy) {
		t.Error("healthy case must not trigger")
	}

	// A3 bound: 10 degraded cells per suite, no more.
	for i := 0; i < maxAutoProfileCells; i++ {
		if !shouldAutoProfile(i, degraded) {
			t.Fatalf("budget of %d should allow cell %d", maxAutoProfileCells, i)
		}
	}
	if shouldAutoProfile(maxAutoProfileCells, degraded) {
		t.Fatalf("budget of %d must be exhausted at %d", maxAutoProfileCells, maxAutoProfileCells)
	}
}

// TestAutoProfileDegradedCell runs one deliberately degraded case through
// RunStrategyComparison and asserts the auto-profile machinery (design
// §7.4): profiles captured, budget consumed, original metrics preserved.
//
// Deliberately degraded: 1 producer at 5000 Mb/s expected — impossible
// rate, so the case always fails validation (rate far below expectation)
// regardless of machine load; only plumbing is asserted, never numbers.
func TestAutoProfileDegradedCell(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping in short mode")
	}

	projectRoot, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("find project root: %v", err)
	}
	binaryPath, err := BuildBinary(projectRoot)
	if err != nil {
		t.Fatalf("build binary: %v", err)
	}
	executor, err := NewExecutor(binaryPath, t.TempDir())
	if err != nil {
		t.Fatalf("new executor: %v", err)
	}
	defer func() { _ = executor.Close() }()

	tc := GenerateStrategyTestCases(StrategyTestMatrixConfig{
		Strategies: []string{testStrategy},
		GOMAXPROCS: []int{0},
		Producers:  []int{1},
		Rates:      []float64{5000}, // unreachable: always degraded
		PacketSize: 1450,
		Frequency:  10,
		Duration:   2 * time.Second,
		BTreeSize:  2000,
	})

	result, err := RunStrategyComparison(context.Background(), executor, tc)
	if err != nil {
		t.Fatalf("RunStrategyComparison: %v", err)
	}

	if result.AutoProfileCells != 1 {
		t.Fatalf("AutoProfileCells = %d, want 1 (degraded cell must trigger)", result.AutoProfileCells)
	}
	if len(result.AutoProfiles) != 2 {
		t.Fatalf("AutoProfiles = %d runs, want 2 (cpu+heap)", len(result.AutoProfiles))
	}
	var sawCPU, sawHeap bool
	for _, r := range result.AutoProfiles {
		switch r.ProfileType {
		case ProfileCPU:
			sawCPU = true
		case ProfileHeap:
			sawHeap = true
		}
		if r.Error != nil {
			t.Errorf("auto-profile %s: %v", r.ProfileType, r.Error)
			continue
		}
		if _, err := os.Stat(r.ProfilePath); err != nil {
			t.Errorf("auto-profile %s: %s missing: %v", r.ProfileType, r.ProfilePath, err)
		}
	}
	if !sawCPU || !sawHeap {
		t.Errorf("profile types: cpu=%v heap=%v, want both", sawCPU, sawHeap)
	}

	// The goroutine dump (design §7.4): the profiled run writes it because
	// -profile is set. The executor points -profilepath at
	// OutputDir/profiles, and cmd/ring writes goroutine-dump.txt there.
	dump := filepath.Join(executor.OutputDir, "profiles", "goroutine-dump.txt")
	data, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read goroutine dump at %s: %v", dump, err)
	}
	if !strings.Contains(string(data), "goroutine") {
		t.Errorf("goroutine dump looks wrong: %q", string(data[:min(len(data), 200)]))
	}

	// Original result must carry its own (failed) validation — the re-run
	// never replaces the measured case.
	if len(result.TestResults) != 1 || result.TestResults[0].Passed {
		t.Fatalf("original degraded result must be preserved: %+v", result.TestResults)
	}
}

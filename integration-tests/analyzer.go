// Package integration_tests drives the end-to-end ring benchmarks: it
// executes the cmd/ring binary over a matrix of configurations, collects
// pprof profiles and writes the HTML reports.
package integration_tests

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/pprof/profile"
)

// ProfileAnalyzer analyzes profile files using go tool pprof
type ProfileAnalyzer struct {
	TopCount int // Number of top entries to extract (default: 5)
}

// NewProfileAnalyzer creates a new profile analyzer
func NewProfileAnalyzer() *ProfileAnalyzer {
	return &ProfileAnalyzer{
		TopCount: 5,
	}
}

// ProfileEntry represents a single entry in the top N output
type ProfileEntry struct {
	Rank     int     // 1-based rank
	Flat     string  // Flat value (e.g., "2.5s", "10MB")
	FlatPct  float64 // Flat percentage
	Sum      float64 // Cumulative sum percentage
	Cum      string  // Cumulative value
	CumPct   float64 // Cumulative percentage
	Function string  // Function name
}

// ProfileAnalysisResult contains the analyzed profile data
type ProfileAnalysisResult struct {
	TestID       string
	ProfileType  ProfileType
	FilePath     string
	TopEntries   []ProfileEntry
	TotalSamples string // e.g., "10.5s" or "50MB"
	Error        error
}

// Analyze parses a profile file and extracts the top entries. It reads the
// pprof protobuf directly (github.com/google/pprof/profile, already a
// dependency of fgprof) instead of shelling out to `go tool pprof -top`,
// so the harness needs no go toolchain in PATH and no output-text parsing.
func (pa *ProfileAnalyzer) Analyze(profPath string, profType ProfileType, testID string) (*ProfileAnalysisResult, error) {
	result := &ProfileAnalysisResult{
		TestID:      testID,
		ProfileType: profType,
		FilePath:    profPath,
	}

	// Contain the read to the profile's own directory: the analyzer only
	// ever reads profiles the harness itself wrote, and os.Root makes that
	// containment kernel-enforced.
	root, err := os.OpenRoot(filepath.Dir(profPath))
	if err != nil {
		result.Error = fmt.Errorf("failed to open profile directory: %w", err)
		return result, result.Error
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(filepath.Base(profPath))
	if err != nil {
		result.Error = fmt.Errorf("failed to open profile: %w", err)
		return result, result.Error
	}
	defer func() { _ = f.Close() }()

	p, err := profile.Parse(f)
	if err != nil {
		result.Error = fmt.Errorf("failed to parse profile: %w", err)
		return result, result.Error
	}

	entries, total, err := pa.top(p, profType)
	if err != nil {
		result.Error = err
		return result, result.Error
	}

	result.TopEntries = entries
	result.TotalSamples = total

	return result, nil
}

// top computes the TopCount functions with the largest self (flat) value,
// matching the columns of `go tool pprof -top`: flat is the sample value
// attributed to the leaf frame of each sample's stack, cum the value
// attributed to every frame, sum% the running total of flat%.
func (pa *ProfileAnalyzer) top(p *profile.Profile, profType ProfileType) ([]ProfileEntry, string, error) {
	idx := sampleIndex(p, profType)
	unit := p.SampleType[idx].Unit

	flat := make(map[string]int64)
	cum := make(map[string]int64)
	var total int64
	for _, s := range p.Sample {
		v := s.Value[idx]
		total += v
		for _, loc := range s.Location {
			cum[locationName(loc)] += v
		}
		// The pprof wire format lists a sample's locations leaf-first.
		if len(s.Location) > 0 {
			flat[locationName(s.Location[0])] += v
		}
	}

	names := make([]string, 0, len(flat))
	for name := range flat {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if flat[names[i]] != flat[names[j]] {
			return flat[names[i]] > flat[names[j]]
		}
		return cum[names[i]] > cum[names[j]]
	})

	if len(names) > pa.TopCount {
		names = names[:pa.TopCount]
	}

	entries := make([]ProfileEntry, 0, len(names))
	var sumPct float64
	for i, name := range names {
		flatPct := pct(flat[name], total)
		cumPct := pct(cum[name], total)
		sumPct += flatPct
		entries = append(entries, ProfileEntry{
			Rank:     i + 1,
			Flat:     fmtValue(flat[name], unit),
			FlatPct:  flatPct,
			Sum:      sumPct,
			Cum:      fmtValue(cum[name], unit),
			CumPct:   cumPct,
			Function: name,
		})
	}

	return entries, fmtValue(total, unit), nil
}

// sampleIndex picks the sample-value column `go tool pprof -top` would use
// for the profile type: the named index where the profile has one, else the
// profile's default (its last sample type, e.g. cpu/nanoseconds or
// mutex delay/nanoseconds).
func sampleIndex(p *profile.Profile, profType ProfileType) int {
	want := ""
	switch profType {
	case ProfileMem, ProfileHeap:
		want = "inuse_space"
	case ProfileAllocs:
		want = "alloc_objects"
	case ProfileCPU:
		want = "cpu"
	case ProfileMutex, ProfileBlock:
		want = "delay"
	}
	for i, st := range p.SampleType {
		if st.Type == want {
			return i
		}
	}
	return len(p.SampleType) - 1
}

// locationName returns the function a location is attributed to: the first
// (innermost) inline frame, as pprof displays it.
func locationName(loc *profile.Location) string {
	if len(loc.Line) == 0 || loc.Line[0].Function == nil {
		return "??"
	}
	return loc.Line[0].Function.Name
}

// pct returns v as a percentage of total.
func pct(v, total int64) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(v) / float64(total)
}

// fmtValue renders a sample value in the unit pprof -top would use: seconds
// or milliseconds for time ("74.69s", "11.20ms"), kB/MB/GB (binary, as
// pprof labels them) for bytes, plain integers for counts.
func fmtValue(v int64, unit string) string {
	switch unit {
	case "nanoseconds":
		return fmtDuration(v)
	case "bytes":
		return fmtBytes(v)
	default: // "count" and anything else
		return fmt.Sprintf("%d", v)
	}
}

func fmtDuration(ns int64) string {
	switch {
	case ns == 0:
		return "0"
	case ns >= 1_000_000_000:
		return fmt.Sprintf("%.2fs", float64(ns)/1e9)
	case ns >= 1_000_000:
		return fmt.Sprintf("%.2fms", float64(ns)/1e6)
	case ns >= 1_000:
		return fmt.Sprintf("%.2fµs", float64(ns)/1e3)
	default:
		return fmt.Sprintf("%dns", ns)
	}
}

func fmtBytes(b int64) string {
	switch {
	case b == 0:
		return "0"
	case b >= 1<<30:
		return fmt.Sprintf("%.2fGB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.2fMB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.2fkB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

// AnalyzeMultiple analyzes multiple profile files
func (pa *ProfileAnalyzer) AnalyzeMultiple(profiles []ProfileRunResult) []ProfileAnalysisResult {
	var results []ProfileAnalysisResult

	for _, pr := range profiles {
		if pr.ProfilePath == "" || pr.Error != nil {
			continue
		}

		result, err := pa.Analyze(pr.ProfilePath, pr.ProfileType, pr.TestCase.ID)
		if err != nil {
			// Store error in result but continue
			result = &ProfileAnalysisResult{
				TestID:      pr.TestCase.ID,
				ProfileType: pr.ProfileType,
				FilePath:    pr.ProfilePath,
				Error:       err,
			}
		}
		results = append(results, *result)
	}

	return results
}

// GetProfileSummary returns a human-readable summary of a profile analysis
func (par *ProfileAnalysisResult) GetProfileSummary() string {
	if par.Error != nil {
		return fmt.Sprintf("Error: %v", par.Error)
	}

	if len(par.TopEntries) == 0 {
		return "No entries found"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Top %d functions (total: %s):\n", len(par.TopEntries), par.TotalSamples)

	for _, e := range par.TopEntries {
		fmt.Fprintf(&sb, "  %d. %s: %s (%.1f%%) cum: %s (%.1f%%)\n",
			e.Rank, e.Function, e.Flat, e.FlatPct, e.Cum, e.CumPct)
	}

	return sb.String()
}

// GenerateRecommendations generates recommendations based on profile analysis
func GenerateRecommendations(analyses []ProfileAnalysisResult) []string {
	var recommendations []string
	seenRecs := make(map[string]bool)

	for _, analysis := range analyses {
		if analysis.Error != nil {
			continue
		}

		for _, entry := range analysis.TopEntries {
			rec := generateRecommendation(entry, analysis.ProfileType)
			if rec != "" && !seenRecs[rec] {
				recommendations = append(recommendations, rec)
				seenRecs[rec] = true
			}
		}
	}

	return recommendations
}

// generateRecommendation generates a recommendation for a single profile entry
func generateRecommendation(entry ProfileEntry, profType ProfileType) string {
	fn := entry.Function

	switch profType {
	case ProfileCPU:
		if strings.Contains(fn, "runtime.usleep") && entry.FlatPct > 30 {
			return "High CPU in runtime.usleep indicates effective rate limiting is working correctly"
		}
		if strings.Contains(fn, "sync/atomic") && entry.FlatPct > 20 {
			return "Significant atomic operations usage - expected for lock-free data structure"
		}
		if strings.Contains(fn, "runtime.mcall") && entry.FlatPct > 15 {
			return "Scheduler overhead detected - consider reducing goroutine count or adding runtime.Gosched()"
		}
		if strings.Contains(fn, "runtime.lock") && entry.FlatPct > 10 {
			return "Lock contention detected - review mutex usage in hot paths"
		}

	case ProfileMem, ProfileHeap:
		if strings.Contains(fn, "sync.(*Pool).Get") && entry.FlatPct > 20 {
			return "Pool allocation overhead detected - pool may be undersized or items recycled too slowly"
		}
		if strings.Contains(fn, "make") && entry.FlatPct > 30 {
			return "Excessive slice/map allocations - consider pre-allocation or pooling"
		}

	case ProfileAllocs:
		if strings.Contains(fn, "newobject") && entry.FlatPct > 50 {
			return "High allocation rate - review hot paths for allocation reduction opportunities"
		}

	case ProfileMutex:
		if entry.FlatPct > 20 {
			return fmt.Sprintf("Mutex contention in %s (%.1f%%) - consider lock-free alternatives or finer-grained locking", fn, entry.FlatPct)
		}

	case ProfileBlock:
		if strings.Contains(fn, "chan") && entry.FlatPct > 20 {
			return "Channel blocking detected - consider buffered channels or alternative synchronization"
		}
	}

	return ""
}

// CompareProfiles compares two profile analyses to detect regressions
func CompareProfiles(baseline, current *ProfileAnalysisResult) *ProfileComparison {
	if baseline == nil || current == nil {
		return nil
	}
	if baseline.ProfileType != current.ProfileType {
		return nil
	}

	comparison := &ProfileComparison{
		ProfileType: baseline.ProfileType,
		Baseline:    baseline,
		Current:     current,
	}

	// Build map of baseline functions
	baselineMap := make(map[string]ProfileEntry)
	for _, e := range baseline.TopEntries {
		baselineMap[e.Function] = e
	}

	// Compare current to baseline
	for _, cur := range current.TopEntries {
		if base, ok := baselineMap[cur.Function]; ok {
			diff := cur.FlatPct - base.FlatPct
			if diff > 5 { // 5% threshold for regression
				comparison.Regressions = append(comparison.Regressions, FunctionDiff{
					Function:    cur.Function,
					BaselinePct: base.FlatPct,
					CurrentPct:  cur.FlatPct,
					DiffPct:     diff,
				})
			} else if diff < -5 { // 5% improvement
				comparison.Improvements = append(comparison.Improvements, FunctionDiff{
					Function:    cur.Function,
					BaselinePct: base.FlatPct,
					CurrentPct:  cur.FlatPct,
					DiffPct:     diff,
				})
			}
		} else {
			// New function in current
			comparison.NewEntries = append(comparison.NewEntries, cur)
		}
	}

	return comparison
}

// ProfileComparison contains the comparison between two profile analyses
type ProfileComparison struct {
	ProfileType  ProfileType
	Baseline     *ProfileAnalysisResult
	Current      *ProfileAnalysisResult
	Regressions  []FunctionDiff
	Improvements []FunctionDiff
	NewEntries   []ProfileEntry
}

// FunctionDiff represents the difference in a function's profile between runs
type FunctionDiff struct {
	Function    string
	BaselinePct float64
	CurrentPct  float64
	DiffPct     float64 // Positive = regression, Negative = improvement
}

// HasRegressions returns true if there are any performance regressions
func (pc *ProfileComparison) HasRegressions() bool {
	return len(pc.Regressions) > 0
}

// Summary returns a summary of the comparison
func (pc *ProfileComparison) Summary() string {
	if pc == nil {
		return "No comparison available"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Profile comparison for %s:\n", pc.ProfileType)

	if len(pc.Regressions) > 0 {
		sb.WriteString("  Regressions:\n")
		for _, r := range pc.Regressions {
			fmt.Fprintf(&sb, "    - %s: %.1f%% -> %.1f%% (+%.1f%%)\n",
				r.Function, r.BaselinePct, r.CurrentPct, r.DiffPct)
		}
	}

	if len(pc.Improvements) > 0 {
		sb.WriteString("  Improvements:\n")
		for _, i := range pc.Improvements {
			fmt.Fprintf(&sb, "    - %s: %.1f%% -> %.1f%% (%.1f%%)\n",
				i.Function, i.BaselinePct, i.CurrentPct, i.DiffPct)
		}
	}

	if len(pc.Regressions) == 0 && len(pc.Improvements) == 0 {
		sb.WriteString("  No significant changes detected\n")
	}

	return sb.String()
}

package integration_tests

import (
	"fmt"
	"time"
)

// TestCase represents a single integration test configuration
type TestCase struct {
	ID         string        // Test identifier (e.g., "T001")
	Name       string        // Human-readable name
	Producers  int           // Number of producers
	Rate       float64       // Per-producer rate in Mb/s
	PacketSize int           // Packet size in bytes
	Frequency  int           // Consumer wake interval in ms
	Duration   time.Duration // Test duration
	RingSize   int           // 0 = auto-calculate
	RingShards int           // Number of shards (0 = match producers)
	BTreeSize  int           // B-tree capacity
	Strategy   string        // Retry strategy (SleepBackoff, NextShard, etc.)
	GOMAXPROCS int           // GOMAXPROCS setting (0 = default)
}

// ExpectedTotalRate returns the expected total throughput in Mb/s
func (tc TestCase) ExpectedTotalRate() float64 {
	return float64(tc.Producers) * tc.Rate
}

// ConfigString returns a short configuration description
func (tc TestCase) ConfigString() string {
	base := fmt.Sprintf("%dp×%.0fMb/%db/%dms",
		tc.Producers, tc.Rate, tc.PacketSize, tc.Frequency)
	if tc.Strategy != "" {
		base += "/" + tc.Strategy
	}
	if tc.GOMAXPROCS > 0 {
		base += fmt.Sprintf("/P%d", tc.GOMAXPROCS)
	}
	return base
}

// TestMatrixConfig defines the parameter ranges for test generation
type TestMatrixConfig struct {
	Producers   []int         // Producer counts to test
	Rates       []float64     // Per-producer rates (Mb/s)
	PacketSizes []int         // Packet sizes (bytes)
	Frequencies []int         // Consumer wake intervals (ms)
	Duration    time.Duration // Test duration for each test
	BTreeSize   int           // B-tree capacity (constant)
}

// DefaultTestMatrixConfig returns the default test matrix configuration
func DefaultTestMatrixConfig() TestMatrixConfig {
	return TestMatrixConfig{
		Producers:   []int{1, 2, 4, 8, 16},
		Rates:       []float64{1, 10, 50, 100},
		PacketSizes: []int{500, 1450, 9000},
		Frequencies: []int{5, 10, 50, 100},
		Duration:    10 * time.Second,
		BTreeSize:   2000,
	}
}

// SmallTestMatrixConfig returns a smaller matrix for quick testing
func SmallTestMatrixConfig() TestMatrixConfig {
	return TestMatrixConfig{
		Producers:   []int{1, 4},
		Rates:       []float64{10, 50},
		PacketSizes: []int{1450},
		Frequencies: []int{10},
		Duration:    5 * time.Second,
		BTreeSize:   2000,
	}
}

// SmokeTestMatrixConfig returns minimal tests for CI/smoke testing
func SmokeTestMatrixConfig() TestMatrixConfig {
	return TestMatrixConfig{
		Producers:   []int{4},
		Rates:       []float64{10},
		PacketSizes: []int{1450},
		Frequencies: []int{10},
		Duration:    3 * time.Second,
		BTreeSize:   2000,
	}
}

// GenerateTestCases generates all test case combinations from the matrix config
func GenerateTestCases(cfg TestMatrixConfig) []TestCase {
	tests := make([]TestCase, 0, len(cfg.Frequencies)*len(cfg.PacketSizes)*len(cfg.Rates)*len(cfg.Producers))
	id := 1

	for _, producers := range cfg.Producers {
		for _, rate := range cfg.Rates {
			for _, packetSize := range cfg.PacketSizes {
				for _, frequency := range cfg.Frequencies {
					tc := TestCase{
						ID:         fmt.Sprintf("T%03d", id),
						Name:       generateTestName(producers, rate, packetSize, frequency),
						Producers:  producers,
						Rate:       rate,
						PacketSize: packetSize,
						Frequency:  frequency,
						Duration:   cfg.Duration,
						RingSize:   0, // auto-calculate
						RingShards: nextPowerOf2(producers),
						BTreeSize:  cfg.BTreeSize,
					}
					tests = append(tests, tc)
					id++
				}
			}
		}
	}

	return tests
}

// GenerateTestCasesFiltered generates test cases with optional filtering
func GenerateTestCasesFiltered(cfg TestMatrixConfig, filter TestFilter) []TestCase {
	all := GenerateTestCases(cfg)
	if filter == nil {
		return all
	}

	var filtered []TestCase
	for _, tc := range all {
		if filter(tc) {
			filtered = append(filtered, tc)
		}
	}
	return filtered
}

// TestFilter is a function that returns true if a test case should be included
type TestFilter func(TestCase) bool

// FilterByMaxRate returns a filter that excludes tests above a rate threshold
func FilterByMaxRate(maxTotalRate float64) TestFilter {
	return func(tc TestCase) bool {
		return tc.ExpectedTotalRate() <= maxTotalRate
	}
}

// FilterByProducers returns a filter for specific producer counts
func FilterByProducers(producers ...int) TestFilter {
	set := make(map[int]bool)
	for _, p := range producers {
		set[p] = true
	}
	return func(tc TestCase) bool {
		return set[tc.Producers]
	}
}

// FilterByPacketSize returns a filter for specific packet sizes
func FilterByPacketSize(sizes ...int) TestFilter {
	set := make(map[int]bool)
	for _, s := range sizes {
		set[s] = true
	}
	return func(tc TestCase) bool {
		return set[tc.PacketSize]
	}
}

// CombineFilters combines multiple filters with AND logic
func CombineFilters(filters ...TestFilter) TestFilter {
	return func(tc TestCase) bool {
		for _, f := range filters {
			if !f(tc) {
				return false
			}
		}
		return true
	}
}

// firstTestCaseID is the conventional ID of the first test in each
// predefined set (goconst: five literal occurrences).
const firstTestCaseID = "T001"

// PredefinedTestSets contains curated sets of test configurations
var PredefinedTestSets = map[string][]TestCase{
	"smoke": {
		{ID: firstTestCaseID, Name: "smoke_basic", Producers: 4, Rate: 10, PacketSize: 1450, Frequency: 10, Duration: 3 * time.Second, BTreeSize: 2000},
	},
	"quick": {
		{ID: firstTestCaseID, Name: "single_producer_10Mbps", Producers: 1, Rate: 10, PacketSize: 1450, Frequency: 10, Duration: 5 * time.Second, BTreeSize: 2000},
		{ID: "T002", Name: "four_producers_10Mbps", Producers: 4, Rate: 10, PacketSize: 1450, Frequency: 10, Duration: 5 * time.Second, BTreeSize: 2000},
		{ID: "T003", Name: "four_producers_50Mbps", Producers: 4, Rate: 50, PacketSize: 1450, Frequency: 10, Duration: 5 * time.Second, BTreeSize: 2000},
		{ID: "T004", Name: "eight_producers_50Mbps", Producers: 8, Rate: 50, PacketSize: 1450, Frequency: 10, Duration: 5 * time.Second, BTreeSize: 2000},
	},
	"standard": {
		{ID: firstTestCaseID, Name: "1p_10Mb_standard", Producers: 1, Rate: 10, PacketSize: 1450, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T002", Name: "4p_10Mb_standard", Producers: 4, Rate: 10, PacketSize: 1450, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T003", Name: "4p_50Mb_standard", Producers: 4, Rate: 50, PacketSize: 1450, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T004", Name: "8p_50Mb_standard", Producers: 8, Rate: 50, PacketSize: 1450, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T005", Name: "8p_100Mb_standard", Producers: 8, Rate: 100, PacketSize: 1450, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T006", Name: "16p_100Mb_standard", Producers: 16, Rate: 100, PacketSize: 1450, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T007", Name: "4p_50Mb_small_pkt", Producers: 4, Rate: 50, PacketSize: 500, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T008", Name: "4p_50Mb_jumbo", Producers: 4, Rate: 50, PacketSize: 9000, Frequency: 10, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T009", Name: "4p_10Mb_slow_consumer", Producers: 4, Rate: 10, PacketSize: 1450, Frequency: 50, Duration: 10 * time.Second, BTreeSize: 2000},
		{ID: "T010", Name: "4p_10Mb_fast_consumer", Producers: 4, Rate: 10, PacketSize: 1450, Frequency: 5, Duration: 10 * time.Second, BTreeSize: 2000},
	},
	// High-throughput tests for demonstrating maximum performance
	"gbps": {
		{ID: firstTestCaseID, Name: "8p_125Mb_1Gbps", Producers: 8, Rate: 125, PacketSize: 1450, Frequency: 5, Duration: 10 * time.Second, RingShards: 8, BTreeSize: 4000},
	},
	"highrate": {
		{ID: firstTestCaseID, Name: "8p_125Mb_1Gbps", Producers: 8, Rate: 125, PacketSize: 1450, Frequency: 5, Duration: 10 * time.Second, RingShards: 8, BTreeSize: 4000},
		{ID: "T002", Name: "16p_125Mb_2Gbps", Producers: 16, Rate: 125, PacketSize: 1450, Frequency: 5, Duration: 10 * time.Second, RingShards: 16, BTreeSize: 8000},
	},
}

// GetPredefinedTestSet returns a predefined test set by name
func GetPredefinedTestSet(name string) ([]TestCase, bool) {
	tests, ok := PredefinedTestSets[name]
	return tests, ok
}

// generateTestName creates a human-readable test name
func generateTestName(producers int, rate float64, packetSize int, frequency int) string {
	var pktDesc string
	switch packetSize {
	case 500:
		pktDesc = "small"
	case 1450:
		pktDesc = "std"
	case 9000:
		pktDesc = "jumbo"
	default:
		pktDesc = fmt.Sprintf("%db", packetSize)
	}

	var freqDesc string
	switch frequency {
	case 5:
		freqDesc = "fast"
	case 10:
		freqDesc = "normal"
	case 50:
		freqDesc = "slow"
	case 100:
		freqDesc = "veryslow"
	default:
		freqDesc = fmt.Sprintf("%dms", frequency)
	}

	return fmt.Sprintf("%dp_%.0fMb_%s_%s", producers, rate, pktDesc, freqDesc)
}

// nextPowerOf2 returns the smallest power of 2 >= n
func nextPowerOf2(n int) int {
	if n <= 1 {
		return 1
	}
	n--
	n |= n >> 1
	n |= n >> 2
	n |= n >> 4
	n |= n >> 8
	n |= n >> 16
	return n + 1
}

// PrintTestMatrix prints a summary of the test matrix
func PrintTestMatrix(tests []TestCase) {
	fmt.Printf("Test Matrix: %d test cases\n", len(tests))
	fmt.Println("=" + string(make([]byte, 79)))
	fmt.Printf("%-6s %-30s %8s %8s %8s %8s %10s\n",
		"ID", "Name", "Prod", "Rate", "PktSize", "Freq", "TotalRate")
	fmt.Println("-" + string(make([]byte, 79)))

	for _, tc := range tests {
		fmt.Printf("%-6s %-30s %8d %7.0f %8d %7dms %9.0f Mb/s\n",
			tc.ID, tc.Name, tc.Producers, tc.Rate, tc.PacketSize, tc.Frequency, tc.ExpectedTotalRate())
	}
	fmt.Println("=" + string(make([]byte, 79)))
}

// MatrixStats returns statistics about a test matrix
type MatrixStats struct {
	TotalTests      int
	UniqueProducers []int
	UniqueRates     []float64
	UniquePackets   []int
	UniqueFreqs     []int
	MinTotalRate    float64
	MaxTotalRate    float64
	EstimatedTime   time.Duration
}

// GetMatrixStats calculates statistics for a test matrix
func GetMatrixStats(tests []TestCase) MatrixStats {
	if len(tests) == 0 {
		return MatrixStats{}
	}

	producerSet := make(map[int]bool)
	rateSet := make(map[float64]bool)
	packetSet := make(map[int]bool)
	freqSet := make(map[int]bool)

	minRate := tests[0].ExpectedTotalRate()
	maxRate := tests[0].ExpectedTotalRate()
	var totalDuration time.Duration

	for _, tc := range tests {
		producerSet[tc.Producers] = true
		rateSet[tc.Rate] = true
		packetSet[tc.PacketSize] = true
		freqSet[tc.Frequency] = true

		rate := tc.ExpectedTotalRate()
		if rate < minRate {
			minRate = rate
		}
		if rate > maxRate {
			maxRate = rate
		}
		totalDuration += tc.Duration
	}

	stats := MatrixStats{
		TotalTests:    len(tests),
		MinTotalRate:  minRate,
		MaxTotalRate:  maxRate,
		EstimatedTime: totalDuration,
	}

	for p := range producerSet {
		stats.UniqueProducers = append(stats.UniqueProducers, p)
	}
	for r := range rateSet {
		stats.UniqueRates = append(stats.UniqueRates, r)
	}
	for p := range packetSet {
		stats.UniquePackets = append(stats.UniquePackets, p)
	}
	for f := range freqSet {
		stats.UniqueFreqs = append(stats.UniqueFreqs, f)
	}

	return stats
}

// =============================================================================
// Strategy Test Configuration
// =============================================================================

// AllStrategies lists all available retry strategies
var AllStrategies = []string{
	"SleepBackoff",
	"NextShard",
	"RandomShard",
	"AdaptiveBackoff",
	"SpinThenYield",
	"Hybrid",
}

// StrategyTestMatrixConfig defines parameters for strategy comparison tests
type StrategyTestMatrixConfig struct {
	Strategies []string      // Strategies to test
	GOMAXPROCS []int         // GOMAXPROCS values to test (0 = default)
	Producers  []int         // Producer counts
	Rates      []float64     // Per-producer rates (Mb/s)
	PacketSize int           // Packet size (constant)
	Frequency  int           // Consumer frequency (constant)
	Duration   time.Duration // Test duration
	BTreeSize  int           // B-tree capacity
}

// DefaultStrategyTestMatrixConfig returns a balanced config for strategy comparison
func DefaultStrategyTestMatrixConfig() StrategyTestMatrixConfig {
	return StrategyTestMatrixConfig{
		Strategies: AllStrategies,
		GOMAXPROCS: []int{0},          // Just default GOMAXPROCS
		Producers:  []int{4, 8},       // Moderate producer counts
		Rates:      []float64{10, 50}, // Moderate rates
		PacketSize: 1450,              // Standard packet size
		Frequency:  10,                // Standard consumer frequency
		Duration:   5 * time.Second,   // Short duration for comparison
		BTreeSize:  2000,
	}
}

// ContentionStrategyTestMatrixConfig returns config for high-contention scenarios
// Uses various GOMAXPROCS to demonstrate contention impact
func ContentionStrategyTestMatrixConfig() StrategyTestMatrixConfig {
	return StrategyTestMatrixConfig{
		Strategies: AllStrategies,
		GOMAXPROCS: []int{1, 2, 4, 0},  // Test with limited and default parallelism
		Producers:  []int{8, 16},       // Higher producer counts = more contention
		Rates:      []float64{50, 100}, // Higher rates = more pressure
		PacketSize: 1450,
		Frequency:  10,
		Duration:   5 * time.Second,
		BTreeSize:  2000,
	}
}

// QuickStrategyTestMatrixConfig returns minimal config for quick validation
func QuickStrategyTestMatrixConfig() StrategyTestMatrixConfig {
	return StrategyTestMatrixConfig{
		Strategies: []string{"SleepBackoff", "NextShard", "SpinThenYield"},
		GOMAXPROCS: []int{0},
		Producers:  []int{4},
		Rates:      []float64{10},
		PacketSize: 1450,
		Frequency:  10,
		Duration:   3 * time.Second,
		BTreeSize:  2000,
	}
}

// HighThroughputStrategyTestConfig returns config for throughput-focused testing
func HighThroughputStrategyTestConfig() StrategyTestMatrixConfig {
	return StrategyTestMatrixConfig{
		Strategies: AllStrategies,
		GOMAXPROCS: []int{0},            // Default (all cores)
		Producers:  []int{8, 16, 32},    // Many producers
		Rates:      []float64{100, 200}, // High rates
		PacketSize: 1450,
		Frequency:  5, // Fast consumer
		Duration:   10 * time.Second,
		BTreeSize:  4000,
	}
}

// GenerateStrategyTestCases generates test cases for strategy comparison
func GenerateStrategyTestCases(cfg StrategyTestMatrixConfig) []TestCase {
	tests := make([]TestCase, 0, len(cfg.Rates)*len(cfg.Producers)*len(cfg.GOMAXPROCS)*len(cfg.Strategies))
	id := 1

	for _, strategy := range cfg.Strategies {
		for _, gomaxprocs := range cfg.GOMAXPROCS {
			for _, producers := range cfg.Producers {
				for _, rate := range cfg.Rates {
					tc := TestCase{
						ID:         fmt.Sprintf("S%03d", id),
						Name:       generateStrategyTestName(strategy, gomaxprocs, producers, rate),
						Producers:  producers,
						Rate:       rate,
						PacketSize: cfg.PacketSize,
						Frequency:  cfg.Frequency,
						Duration:   cfg.Duration,
						RingSize:   0, // auto-calculate
						RingShards: nextPowerOf2(producers),
						BTreeSize:  cfg.BTreeSize,
						Strategy:   strategy,
						GOMAXPROCS: gomaxprocs,
					}
					tests = append(tests, tc)
					id++
				}
			}
		}
	}

	return tests
}

// generateStrategyTestName creates a descriptive name for strategy tests
func generateStrategyTestName(strategy string, gomaxprocs int, producers int, rate float64) string {
	name := fmt.Sprintf("%s_%dp_%.0fMb", strategy, producers, rate)
	if gomaxprocs > 0 {
		name += fmt.Sprintf("_P%d", gomaxprocs)
	}
	return name
}

// FilterByStrategy returns a filter for specific strategies
func FilterByStrategy(strategies ...string) TestFilter {
	set := make(map[string]bool)
	for _, s := range strategies {
		set[s] = true
	}
	return func(tc TestCase) bool {
		if tc.Strategy == "" {
			return true // Don't filter non-strategy tests
		}
		return set[tc.Strategy]
	}
}

// FilterByGOMAXPROCS returns a filter for specific GOMAXPROCS values
func FilterByGOMAXPROCS(values ...int) TestFilter {
	set := make(map[int]bool)
	for _, v := range values {
		set[v] = true
	}
	return func(tc TestCase) bool {
		return set[tc.GOMAXPROCS]
	}
}

// Strategy-specific predefined test sets
func init() {
	// Add strategy test sets to PredefinedTestSets
	PredefinedTestSets["strategy-quick"] = GenerateStrategyTestCases(QuickStrategyTestMatrixConfig())
	PredefinedTestSets["strategy-standard"] = GenerateStrategyTestCases(DefaultStrategyTestMatrixConfig())
	PredefinedTestSets["strategy-contention"] = GenerateStrategyTestCases(ContentionStrategyTestMatrixConfig())
	PredefinedTestSets["strategy-throughput"] = GenerateStrategyTestCases(HighThroughputStrategyTestConfig())
	PredefinedTestSets["contention-scaling"] = ContentionScalingTestCases()
	PredefinedTestSets["shard-scaling"] = ShardScalingTestCases()
	PredefinedTestSets["consumer-scaling"] = ConsumerScalingTestCases()
}

// scalingTestCase is the shared builder for the Phase 5 scaling testsets
// (plan D5.1–D5.3): one swept axis per set, everything else fixed, so a
// result difference across a set is attributable to that axis.
func scalingTestCase(id int, strategy string, producers int, rate float64,
	frequencyMs, shards int, duration time.Duration, btreeSize int, axis string) TestCase {
	return TestCase{
		ID:         fmt.Sprintf("S%03d", id),
		Name:       fmt.Sprintf("%s: %dp×%gMb f=%dms sh=%d", axis, producers, rate, frequencyMs, shards),
		Producers:  producers,
		Rate:       rate,
		PacketSize: 1450,
		Frequency:  frequencyMs,
		Duration:   duration,
		RingSize:   0, // auto-calculate
		RingShards: shards,
		BTreeSize:  btreeSize,
		Strategy:   strategy,
		GOMAXPROCS: 0,
	}
}

// ContentionScalingTestCases (plan D5.1) holds total offered load constant
// at 400 Mb/s while producer count — and with it write-side contention —
// scales: 4p×100 / 8p×50 / 16p×25 / 32p×12.5, all strategies, 10s cases.
// 400 Mb/s is far below the ~2320 Mb/s consumer ceiling, so consumer drain
// cannot mask write-side effects; the 32p cell is the verified
// spinner-starvation shape on a 24-thread machine.
func ContentionScalingTestCases() []TestCase {
	cells := []struct {
		producers int
		rate      float64
	}{
		{4, 100}, {8, 50}, {16, 25}, {32, 12.5},
	}
	tests := make([]TestCase, 0, len(cells)*len(AllStrategies))
	id := 1
	for _, strategy := range AllStrategies {
		for _, c := range cells {
			tests = append(tests, scalingTestCase(id, strategy, c.producers, c.rate,
				5, nextPowerOf2(c.producers), 10*time.Second, 2000, "contention"))
			id++
		}
	}
	return tests
}

// ShardScalingTestCases (plan D5.2) sweeps shard count with load fixed at
// 8p×100 Mb/s: RingShards 8/16/32/64, all strategies, 10s cases. The
// per-shard casFail spread (Shards: line) is the measurement this set
// exists for — whether imbalance is structural or an artifact of count.
func ShardScalingTestCases() []TestCase {
	shards := []int{8, 16, 32, 64}
	tests := make([]TestCase, 0, len(shards)*len(AllStrategies))
	id := 1
	for _, strategy := range AllStrategies {
		for _, sh := range shards {
			tests = append(tests, scalingTestCase(id, strategy, 8, 100,
				5, sh, 10*time.Second, 2000, "shard"))
			id++
		}
	}
	return tests
}

// ConsumerScalingTestCases (plan D5.3) sweeps consumer wake cadence with
// load fixed at 16p×100 Mb/s (1600 Mb/s offered): Frequency 5/10/20/50 ms,
// all strategies, 10s cases. ReadBatch(1000) × wakes/s × 1450B predicts
// drain ceilings of ~2320/1160/580/232 Mb/s — the ceiling-vs-cadence curve.
func ConsumerScalingTestCases() []TestCase {
	frequencies := []int{5, 10, 20, 50}
	tests := make([]TestCase, 0, len(frequencies)*len(AllStrategies))
	id := 1
	for _, strategy := range AllStrategies {
		for _, f := range frequencies {
			tests = append(tests, scalingTestCase(id, strategy, 16, 100,
				f, 16, 10*time.Second, 4000, "consumer"))
			id++
		}
	}
	return tests
}

// strategyTestSet resolves a -testset name for TestStrategyComparison to
// its cases; names outside the strategy/scaling sets fall back to
// strategy-quick (the pre-existing behavior — e.g. -testset=quick must not
// silently run the functional quick set under the strategy runner).
func strategyTestSet(name string) []TestCase {
	strategySets := map[string]bool{
		"strategy-quick":      true,
		"strategy-standard":   true,
		"strategy-contention": true,
		"strategy-throughput": true,
		"contention-scaling":  true,
		"shard-scaling":       true,
		"consumer-scaling":    true,
	}
	if strategySets[name] {
		if tests, ok := GetPredefinedTestSet(name); ok {
			return tests
		}
	}
	tests, _ := GetPredefinedTestSet("strategy-quick")
	return tests
}

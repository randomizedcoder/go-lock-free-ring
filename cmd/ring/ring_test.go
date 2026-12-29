package main

import (
	"fmt"
	"strings"
	"testing"

	ring "github.com/randomizedcoder/go-lock-free-ring"
)

// calculateRingSizeTests is the table for TestCalculateRingSize; it is
// file-level so the test function stays a compact read.
var calculateRingSizeTests = []struct {
	name           string
	producers      int
	rateMbps       float64
	packetSize     int
	frequencyMs    int
	sizeMultiplier float64
	// shards is the ring shard count for the per-shard depth floor;
	// 0 disables the floor (the pre-fix behavior, kept so the legacy
	// expectations stay pinned).
	shards int
	want   int
}{
	// Minimum size enforcement
	{
		name:           "very low rate returns minimum 64",
		producers:      1,
		rateMbps:       0.1,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           64,
	},
	// Standard calculations
	{
		name:           "4 producers 10Mbps 10ms",
		producers:      4,
		rateMbps:       10.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           128,
	},
	{
		name:           "4 producers 50Mbps 10ms",
		producers:      4,
		rateMbps:       50.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           512,
	},
	{
		name:           "8 producers 50Mbps 10ms",
		producers:      8,
		rateMbps:       50.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           1024,
	},
	{
		name:           "16 producers 100Mbps 10ms",
		producers:      16,
		rateMbps:       100.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           4096,
	},
	// Longer consumer interval
	{
		name:           "4 producers 10Mbps 100ms (10x interval)",
		producers:      4,
		rateMbps:       10.0,
		packetSize:     1450,
		frequencyMs:    100,
		sizeMultiplier: 2.0,
		want:           1024,
	},
	// Different multiplier
	{
		name:           "4 producers 10Mbps 10ms 4x multiplier",
		producers:      4,
		rateMbps:       10.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 4.0,
		want:           256,
	},
	// Small packet size (more packets per Mb)
	{
		name:           "small packets 500 bytes",
		producers:      4,
		rateMbps:       10.0,
		packetSize:     500,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           256,
	},
	// Single producer low rate
	{
		name:           "1 producer 1Mbps 10ms",
		producers:      1,
		rateMbps:       1.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           64,
	},
	// High producer count
	{
		name:           "32 producers 100Mbps 10ms",
		producers:      32,
		rateMbps:       100.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		want:           8192,
	},
	// Very long consumer interval
	{
		name:           "4 producers 10Mbps 1000ms (1s interval)",
		producers:      4,
		rateMbps:       10.0,
		packetSize:     1450,
		frequencyMs:    1000,
		sizeMultiplier: 2.0,
		want:           8192,
	},
	// Per-shard depth floor (PLAN-SHARD-SCALING.md B.2): sizing only
	// the total divided 1024 slots across 64 shards into 16-deep home
	// shards, collapsing stay-on-shard throughput to
	// liveCapacity/BackoffDuration. These cells pin the floor.
	{
		name:           "8p 100Mbps 5ms, 64 shards (collapse cell)",
		producers:      8,
		rateMbps:       100.0,
		packetSize:     1450,
		frequencyMs:    5,
		sizeMultiplier: 2.0,
		shards:         64,
		// old total 1024; per-shard 86.2 -> depth 128; 128*64
		want: 8192,
	},
	{
		name:           "8p 100Mbps 1ms, 64 shards (interval coupling)",
		producers:      8,
		rateMbps:       100.0,
		packetSize:     1450,
		frequencyMs:    1,
		sizeMultiplier: 2.0,
		shards:         64,
		// old total 256 (4-deep shards!); per-shard 17.2 -> depth 32
		want: 2048,
	},
	{
		name:           "8p 50Mbps 10ms, 4 shards (floor never binds)",
		producers:      8,
		rateMbps:       50.0,
		packetSize:     1450,
		frequencyMs:    10,
		sizeMultiplier: 2.0,
		shards:         4,
		// old total 1024; floor 128*4 = 512 <= 1024
		want: 1024,
	},
	{
		name:           "16p 100Mbps 5ms, 16 shards (floor equals total)",
		producers:      16,
		rateMbps:       100.0,
		packetSize:     1450,
		frequencyMs:    5,
		sizeMultiplier: 2.0,
		shards:         16,
		// old total 1379 -> 2048; floor 128*16 = 2048
		want: 2048,
	},
}

func TestCalculateRingSize(t *testing.T) {
	for _, tt := range calculateRingSizeTests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateRingSize(tt.producers, tt.rateMbps, tt.packetSize,
				tt.frequencyMs, tt.sizeMultiplier, tt.shards)
			if got != tt.want {
				// Calculate intermediate values for debugging
				packetsPerSecPerProducer := (tt.rateMbps * 1_000_000) / (8.0 * float64(tt.packetSize))
				totalPacketsPerSec := packetsPerSecPerProducer * float64(tt.producers)
				packetsPerInterval := totalPacketsPerSec * float64(tt.frequencyMs) / 1000.0
				t.Errorf("CalculateRingSize() = %d, want %d\n"+
					"  packetsPerSecPerProducer=%.2f, totalPacketsPerSec=%.2f, packetsPerInterval=%.2f",
					got, tt.want, packetsPerSecPerProducer, totalPacketsPerSec, packetsPerInterval)
			}
		})
	}
}

func TestCalculateRingSizeEdgeCases(t *testing.T) {
	// Zero producers should return minimum
	size := CalculateRingSize(0, 10.0, 1450, 10, 2.0, 64)
	if size != 64 {
		t.Errorf("zero producers: got %d, want 64", size)
	}

	// Zero rate should return minimum
	size = CalculateRingSize(4, 0, 1450, 10, 2.0, 64)
	if size != 64 {
		t.Errorf("zero rate: got %d, want 64", size)
	}

	// Zero packet size should return minimum
	size = CalculateRingSize(4, 10.0, 0, 10, 2.0, 64)
	if size != 64 {
		t.Errorf("zero packet size: got %d, want 64", size)
	}

	// Zero frequency should return minimum
	size = CalculateRingSize(4, 10.0, 1450, 0, 2.0, 64)
	if size != 64 {
		t.Errorf("zero frequency: got %d, want 64", size)
	}

	// Negative values should return minimum
	size = CalculateRingSize(-1, 10.0, 1450, 10, 2.0, 64)
	if size != 64 {
		t.Errorf("negative producers: got %d, want 64", size)
	}

	// Very high rate should produce large size
	size = CalculateRingSize(32, 1000.0, 1450, 10, 2.0, 8)
	if size < 32768 {
		t.Errorf("very high rate: got %d, want >= 32768", size)
	}
}

func TestNextPowerOf2(t *testing.T) {
	tests := []struct {
		input int
		want  int
	}{
		{0, 1},
		{1, 1},
		{2, 2},
		{3, 4},
		{4, 4},
		{5, 8},
		{7, 8},
		{8, 8},
		{9, 16},
		{15, 16},
		{16, 16},
		{17, 32},
		{31, 32},
		{32, 32},
		{33, 64},
		{63, 64},
		{64, 64},
		{65, 128},
		{127, 128},
		{128, 128},
		{129, 256},
		{255, 256},
		{256, 256},
		{257, 512},
		{511, 512},
		{512, 512},
		{513, 1024},
		{1000, 1024},
		{1023, 1024},
		{1024, 1024},
		{1025, 2048},
		{2000, 2048},
		{4000, 4096},
		{8000, 8192},
		{16000, 16384},
		{32000, 32768},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("input_%d", tt.input), func(t *testing.T) {
			got := nextPowerOf2(tt.input)
			if got != tt.want {
				t.Errorf("nextPowerOf2(%d) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

func TestNextPowerOf2IsPowerOf2(t *testing.T) {
	// Test that all results are actually powers of 2
	for i := 0; i <= 10000; i += 100 {
		result := nextPowerOf2(i)
		if result > 0 && (result&(result-1)) != 0 {
			t.Errorf("nextPowerOf2(%d) = %d, which is not a power of 2", i, result)
		}
	}
}

func TestNextPowerOf2IsMinimal(t *testing.T) {
	// Test that result is the smallest power of 2 >= input
	for i := 1; i <= 10000; i++ {
		result := nextPowerOf2(i)
		if result < i {
			t.Errorf("nextPowerOf2(%d) = %d, which is less than input", i, result)
		}
		// Check that result/2 would be too small (unless result is 1)
		if result > 1 && result/2 >= i {
			t.Errorf("nextPowerOf2(%d) = %d, but %d would also work", i, result, result/2)
		}
	}
}

func TestValidateFlags(t *testing.T) {
	// Save original values
	origPacketSize := *packetSize
	origRate := *rateMbps
	origProducers := *numProducers
	origShards := *ringShards
	origBtreeSize := *btreeSizeFlag
	origFrequency := *frequencyMs
	origMultiplier := *sizeMultiplier

	// Restore after test
	defer func() {
		*packetSize = origPacketSize
		*rateMbps = origRate
		*numProducers = origProducers
		*ringShards = origShards
		*btreeSizeFlag = origBtreeSize
		*frequencyMs = origFrequency
		*sizeMultiplier = origMultiplier
	}()

	// Test valid configuration
	*packetSize = 1450
	*rateMbps = 10.0
	*numProducers = 4
	*ringShards = 4
	*btreeSizeFlag = 2000
	*frequencyMs = 10
	*sizeMultiplier = 2.0

	if err := validateFlags(); err != nil {
		t.Errorf("valid config should not error: %v", err)
	}

	// Test invalid packetSize
	*packetSize = 0
	if err := validateFlags(); err == nil {
		t.Error("packetSize=0 should error")
	}
	*packetSize = -1
	if err := validateFlags(); err == nil {
		t.Error("packetSize=-1 should error")
	}
	*packetSize = 1450

	// Test invalid rate
	*rateMbps = 0
	if err := validateFlags(); err == nil {
		t.Error("rate=0 should error")
	}
	*rateMbps = -1
	if err := validateFlags(); err == nil {
		t.Error("rate=-1 should error")
	}
	*rateMbps = 10.0

	// Test invalid producers
	*numProducers = 0
	if err := validateFlags(); err == nil {
		t.Error("producers=0 should error")
	}
	*numProducers = 4

	// Test invalid ringShards
	*ringShards = 0
	if err := validateFlags(); err == nil {
		t.Error("ringShards=0 should error")
	}
	*ringShards = 4

	// Test invalid btreeSize
	*btreeSizeFlag = 0
	if err := validateFlags(); err == nil {
		t.Error("btreeSize=0 should error")
	}
	*btreeSizeFlag = 2000

	// Test invalid frequency
	*frequencyMs = 0
	if err := validateFlags(); err == nil {
		t.Error("frequency=0 should error")
	}
	*frequencyMs = 10

	// Test invalid sizeMultiplier
	*sizeMultiplier = 0
	if err := validateFlags(); err == nil {
		t.Error("sizeMultiplier=0 should error")
	}
	*sizeMultiplier = 2.0
}

// Benchmark the ring size calculation
func BenchmarkCalculateRingSize(b *testing.B) {
	for i := 0; i < b.N; i++ {
		CalculateRingSize(4, 10.0, 1450, 10, 2.0, 4)
	}
}

func BenchmarkNextPowerOf2(b *testing.B) {
	inputs := []int{1, 10, 100, 1000, 10000, 100000}
	for _, input := range inputs {
		b.Run(fmt.Sprintf("input_%d", input), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				nextPowerOf2(input)
			}
		})
	}
}

// resolveAutoStrategyTests is the table for TestResolveAutoStrategy; it
// pins the strategy=Auto rule at the measured collapse-table points
// (STRATEGY-TEST-ANALYSIS.md): STY holds at 16/24 (0.67), collapses at
// 32/24 (1.33) and 16/8 (2.0), and the heterogeneous Apple class
// collapsed already at 16/15 (1.07) — every point above 0.75 must
// resolve to AdaptiveBackoff.
var resolveAutoStrategyTests = []struct {
	name         string
	producers    int
	gomaxprocs   int
	want         ring.RetryStrategy
	wantInReason string
}{
	{name: "1p/1t (ratio 1.0 → AB)", producers: 1, gomaxprocs: 1, want: ring.AdaptiveBackoff},
	{name: "3p/4t boundary (0.75)", producers: 3, gomaxprocs: 4, want: ring.SpinThenYield},
	{name: "8p/24t", producers: 8, gomaxprocs: 24, want: ring.SpinThenYield},
	{name: "16p/24t held (0.67)", producers: 16, gomaxprocs: 24, want: ring.SpinThenYield},
	{name: "18p/24t boundary (0.75)", producers: 18, gomaxprocs: 24, want: ring.SpinThenYield},
	{name: "16p/15t Apple collapsed (1.07)", producers: 16, gomaxprocs: 15, want: ring.AdaptiveBackoff},
	{name: "20p/24t (0.83)", producers: 20, gomaxprocs: 24, want: ring.AdaptiveBackoff},
	{name: "32p/24t collapsed (1.33)", producers: 32, gomaxprocs: 24, want: ring.AdaptiveBackoff},
	{name: "16p/8t collapsed (2.0)", producers: 16, gomaxprocs: 8, want: ring.AdaptiveBackoff},
}

func TestResolveAutoStrategy(t *testing.T) {
	for _, tt := range resolveAutoStrategyTests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := resolveAutoStrategy(tt.producers, tt.gomaxprocs)
			if got != tt.want {
				t.Errorf("resolveAutoStrategy(%d, %d) = %v, want %v",
					tt.producers, tt.gomaxprocs, got, tt.want)
			}
			for _, needle := range []string{
				"producers=" + fmt.Sprint(tt.producers),
				"GOMAXPROCS=" + fmt.Sprint(tt.gomaxprocs),
				"ratio",
			} {
				if !strings.Contains(reason, needle) {
					t.Errorf("reason %q missing %q", reason, needle)
				}
			}
		})
	}
}

// TestResolveAutoStrategyDegenerate pins the guard: GOMAXPROCS < 1 is
// clamped so the ratio never divides by zero.
func TestResolveAutoStrategyDegenerate(t *testing.T) {
	got, reason := resolveAutoStrategy(16, 0)
	if got != ring.AdaptiveBackoff || !strings.Contains(reason, "GOMAXPROCS=1") {
		t.Errorf("resolveAutoStrategy(16, 0) = %v, %q; want AdaptiveBackoff with GOMAXPROCS=1", got, reason)
	}
}

// TestParseStrategyRejectsAuto documents that parseStrategy is the
// literal-strategy parser only: "auto" is resolved by main from
// producers and GOMAXPROCS, never parsed as a constant.
func TestParseStrategyRejectsAuto(t *testing.T) {
	if _, err := parseStrategy("auto"); err == nil {
		t.Error(`parseStrategy("auto") = nil error; Auto is main's job (see resolveAutoStrategy)`)
	}
}

// TestValidateFlagsReaders pins the Phase A.2 guards: readers must be
// positive, divide ringShards evenly (the contiguous-block partition),
// and cannot run with -diag (single-consumer instrumentation).
func TestValidateFlagsReaders(t *testing.T) {
	origReaders, origShards, origDiag := *readersFlag, *ringShards, *diagFlag
	defer func() {
		*readersFlag, *ringShards, *diagFlag = origReaders, origShards, origDiag
	}()

	*diagFlag = false
	*ringShards = 16
	cases := []struct {
		name    string
		readers int
		wantErr bool
	}{
		{"one", 1, false},
		{"two divides 16", 2, false},
		{"four divides 16", 4, false},
		{"zero", 0, true},
		{"negative", -1, true},
		{"three does not divide 16", 3, true},
		{"seventeen exceeds 16", 17, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			*readersFlag = tc.readers
			err := validateFlags()
			if (err != nil) != tc.wantErr {
				t.Errorf("validateFlags() with readers=%d: err=%v, wantErr=%v", tc.readers, err, tc.wantErr)
			}
		})
	}

	// diag conflict: readers>1 with diag on must fail even when valid.
	*readersFlag, *diagFlag = 2, true
	if err := validateFlags(); err == nil {
		t.Error("validateFlags() with readers=2 diag=true: nil error, want the single-consumer diag conflict")
	}
}

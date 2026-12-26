package integration_tests

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ParsedMetrics contains metrics extracted from cmd/ring output
type ParsedMetrics struct {
	// Ring size (auto-calculated or specified)
	RingSize       int
	RingShards     int
	AutoCalculated bool

	// Per-interval stats (from [stats] lines)
	IntervalStats []IntervalStat

	// Final statistics
	Produced  uint64
	Dropped   uint64
	Consumed  uint64
	Trimmed   uint64
	DropRate  float64
	BTreeSize int

	// Layer-2 diagnostics; nil when absent (pre-Phase-2 log or -diag=false)
	Diagnostics *Diagnostics

	// Shutdown timing
	ShutdownDuration time.Duration

	// Calculated rates (from interval stats)
	AverageRate float64
	MinRate     float64
	MaxRate     float64
}

// IntervalStat represents one [stats] log line
type IntervalStat struct {
	Inserted uint64
	Trimmed  uint64
	Rate     float64 // Mb/s
	BTreeLen int
	RingLen  int
	RingCap  int
	Produced uint64
	Dropped  uint64
}

// Diagnostics holds the Layer-2 diagnostic block (cmd/ring, design §6.3).
// ParsedMetrics.Diagnostics is nil when the log predates Phase 2 or was run
// with -diag=false — consumers must nil-check.
type Diagnostics struct {
	// Metrics: writes=… casFail=… slotContended=… staleSnap=… fullRejected=… reads=…
	Writes        uint64
	CasFail       uint64
	SlotContended uint64
	StaleSnap     uint64
	FullRejected  uint64
	Reads         uint64

	// Drain: wakes=… idle=… itemsP50=… itemsP99=… maxItems=…
	Wakes     uint64
	IdleWakes uint64
	ItemsP50  int
	ItemsP99  int
	MaxItems  int

	// Latency ns: p50=… p99=… p999=… max=… n=…
	LatencyP50Ns  uint64
	LatencyP99Ns  uint64
	LatencyP999Ns uint64
	LatencyMaxNs  uint64
	LatencyN      uint64

	// Consumer: insertNs=… trimNs=… heapBytes=… gcCount=… gcPauseNs=…
	InsertNs  uint64
	TrimNs    uint64
	HeapBytes uint64
	GCCount   uint64
	GCPauseNs uint64

	// Shards: per-shard casFail/slotContended lists (Phase 4 line); nil
	// when the log predates it.
	ShardCasFail       []uint64
	ShardSlotContended []uint64
}

// Regular expressions for parsing
var (
	// Ring size auto-calculated: 128 (4 producers × 10.0 Mb/s, 10ms interval, 2.0x multiplier)
	ringSizeAutoRe = regexp.MustCompile(`Ring size auto-calculated: (\d+)`)
	// Ring size: 2048 (user-specified)
	ringSizeUserRe = regexp.MustCompile(`Ring size: (\d+) \(user-specified\)`)

	// [stats] inserted=3452 trimmed=1452 rate=40.02 Mb/s btree=2000 ring=0/128 produced=3452 dropped=0
	// Unanchored: Phase 2 appends casFail/fullReject/idleWakes and future
	// fields stay compatible the same way.
	statsRe = regexp.MustCompile(`\[stats\] inserted=(\d+) trimmed=(\d+) rate=([\d.]+) Mb/s btree=(\d+) ring=(\d+)/(\d+) produced=(\d+) dropped=(\d+)`)

	// Phase 2 diagnostic block (design §6.3). All unanchored for the same
	// reason as statsRe: appended fields must not break parsing.
	//
	// Metrics: writes=10351 casFail=0 slotContended=0 staleSnap=0 fullRejected=0 reads=10351
	ringMetricsRe = regexp.MustCompile(`Metrics: writes=(\d+) casFail=(\d+) slotContended=(\d+) staleSnap=(\d+) fullRejected=(\d+) reads=(\d+)`)
	// Drain: wakes=300 idle=0 itemsP50=36 itemsP99=36 maxItems=37
	drainRe = regexp.MustCompile(`Drain: wakes=(\d+) idle=(\d+) itemsP50=(\d+) itemsP99=(\d+) maxItems=(\d+)`)
	// Latency ns: p50=5008203 p99=10569450 p999=10569450 max=10569450 n=10349
	latencyNsRe = regexp.MustCompile(`Latency ns: p50=(\d+) p99=(\d+) p999=(\d+) max=(\d+) n=(\d+)`)
	// Consumer: insertNs=4103358 trimNs=2390849 heapBytes=4054536 gcCount=1 gcPauseNs=408580
	consumerRe = regexp.MustCompile(`Consumer: insertNs=(\d+) trimNs=(\d+) heapBytes=(\d+) gcCount=(\d+) gcPauseNs=(\d+)`)
	// Shards: casFail=5,7,0,0 slotContended=2,3,0,0 (Phase 4; per-shard
	// spread for the shard-imbalance rule — absent in pre-Phase-4 logs)
	shardsRe = regexp.MustCompile(`Shards: casFail=([\d,]*) slotContended=([\d,]*)`)

	// Final stats
	producedRe  = regexp.MustCompile(`Produced: (\d+)`)
	droppedRe   = regexp.MustCompile(`Dropped:\s+(\d+) \(([\d.]+)%\)`)
	consumedRe  = regexp.MustCompile(`Consumed: (\d+)`)
	trimmedRe   = regexp.MustCompile(`Trimmed:\s+(\d+)`)
	btreeSizeRe = regexp.MustCompile(`BTree final size: (\d+)`)

	// Clean shutdown completed in 10.701µs
	shutdownRe = regexp.MustCompile(`Clean shutdown completed in ([\d.]+)(µs|ms|s)`)
)

// ParseOutput parses the stdout from cmd/ring and extracts metrics
func ParseOutput(stdout string) (*ParsedMetrics, error) {
	metrics := &ParsedMetrics{
		MinRate: -1, // sentinel for "not set"
	}

	lines := strings.Split(stdout, "\n")

	for _, line := range lines {
		// Parse ring size
		if matches := ringSizeAutoRe.FindStringSubmatch(line); matches != nil {
			metrics.RingSize, _ = strconv.Atoi(matches[1])
			metrics.AutoCalculated = true
		} else if matches := ringSizeUserRe.FindStringSubmatch(line); matches != nil {
			metrics.RingSize, _ = strconv.Atoi(matches[1])
			metrics.AutoCalculated = false
		}

		// Parse interval stats
		if matches := statsRe.FindStringSubmatch(line); matches != nil {
			stat := IntervalStat{}
			stat.Inserted, _ = strconv.ParseUint(matches[1], 10, 64)
			stat.Trimmed, _ = strconv.ParseUint(matches[2], 10, 64)
			stat.Rate, _ = strconv.ParseFloat(matches[3], 64)
			stat.BTreeLen, _ = strconv.Atoi(matches[4])
			stat.RingLen, _ = strconv.Atoi(matches[5])
			stat.RingCap, _ = strconv.Atoi(matches[6])
			stat.Produced, _ = strconv.ParseUint(matches[7], 10, 64)
			stat.Dropped, _ = strconv.ParseUint(matches[8], 10, 64)
			metrics.IntervalStats = append(metrics.IntervalStats, stat)
		}

		// Parse final stats
		if matches := producedRe.FindStringSubmatch(line); matches != nil {
			metrics.Produced, _ = strconv.ParseUint(matches[1], 10, 64)
		}
		if matches := droppedRe.FindStringSubmatch(line); matches != nil {
			metrics.Dropped, _ = strconv.ParseUint(matches[1], 10, 64)
			metrics.DropRate, _ = strconv.ParseFloat(matches[2], 64)
		}
		if matches := consumedRe.FindStringSubmatch(line); matches != nil {
			metrics.Consumed, _ = strconv.ParseUint(matches[1], 10, 64)
		}
		if matches := trimmedRe.FindStringSubmatch(line); matches != nil {
			metrics.Trimmed, _ = strconv.ParseUint(matches[1], 10, 64)
		}
		if matches := btreeSizeRe.FindStringSubmatch(line); matches != nil {
			metrics.BTreeSize, _ = strconv.Atoi(matches[1])
		}

		// Parse Phase 2 diagnostics (lazily allocated on first match)
		metrics.parseDiagnosticsLine(line)

		// Parse shutdown duration
		if matches := shutdownRe.FindStringSubmatch(line); matches != nil {
			value, _ := strconv.ParseFloat(matches[1], 64)
			unit := matches[2]
			switch unit {
			case "µs":
				metrics.ShutdownDuration = time.Duration(value * float64(time.Microsecond))
			case "ms":
				metrics.ShutdownDuration = time.Duration(value * float64(time.Millisecond))
			case "s":
				metrics.ShutdownDuration = time.Duration(value * float64(time.Second))
			}
		}
	}

	// Calculate rate statistics from interval stats
	if len(metrics.IntervalStats) > 0 {
		var sum float64
		for _, stat := range metrics.IntervalStats {
			sum += stat.Rate
			if metrics.MinRate < 0 || stat.Rate < metrics.MinRate {
				metrics.MinRate = stat.Rate
			}
			if stat.Rate > metrics.MaxRate {
				metrics.MaxRate = stat.Rate
			}
		}
		metrics.AverageRate = sum / float64(len(metrics.IntervalStats))
	}

	if metrics.MinRate < 0 {
		metrics.MinRate = 0
	}

	return metrics, nil
}

// diagnostics lazily allocates m.Diagnostics so pre-Phase-2 logs (or
// -diag=false runs) leave it nil.
func (m *ParsedMetrics) diagnostics() *Diagnostics {
	if m.Diagnostics == nil {
		m.Diagnostics = &Diagnostics{}
	}
	return m.Diagnostics
}

// parseUintGroup parses every capture group as uint64; unparseable groups
// become 0 (the parser is garbage-safe by contract).
func parseUintGroup(matches []string) []uint64 {
	out := make([]uint64, len(matches))
	for i, m := range matches {
		out[i], _ = strconv.ParseUint(m, 10, 64)
	}
	return out
}

// parseDiagnosticsLine fills m.Diagnostics from a Phase 2 diagnostic line
// (design §6.3). Lazily allocates on the first match; non-matching lines
// are a no-op.
func (m *ParsedMetrics) parseDiagnosticsLine(line string) {
	if matches := ringMetricsRe.FindStringSubmatch(line); matches != nil {
		v := parseUintGroup(matches[1:])
		d := m.diagnostics()
		d.Writes, d.CasFail, d.SlotContended = v[0], v[1], v[2]
		d.StaleSnap, d.FullRejected, d.Reads = v[3], v[4], v[5]
	}
	if matches := drainRe.FindStringSubmatch(line); matches != nil {
		d := m.diagnostics()
		// Item counts are plain ints in the log; parse them as such (no
		// uint64→int conversion for gosec to flag).
		d.Wakes, _ = strconv.ParseUint(matches[1], 10, 64)
		d.IdleWakes, _ = strconv.ParseUint(matches[2], 10, 64)
		d.ItemsP50, _ = strconv.Atoi(matches[3])
		d.ItemsP99, _ = strconv.Atoi(matches[4])
		d.MaxItems, _ = strconv.Atoi(matches[5])
	}
	if matches := latencyNsRe.FindStringSubmatch(line); matches != nil {
		v := parseUintGroup(matches[1:])
		d := m.diagnostics()
		d.LatencyP50Ns, d.LatencyP99Ns, d.LatencyP999Ns = v[0], v[1], v[2]
		d.LatencyMaxNs, d.LatencyN = v[3], v[4]
	}
	if matches := consumerRe.FindStringSubmatch(line); matches != nil {
		v := parseUintGroup(matches[1:])
		d := m.diagnostics()
		d.InsertNs, d.TrimNs, d.HeapBytes = v[0], v[1], v[2]
		d.GCCount, d.GCPauseNs = v[3], v[4]
	}
	if matches := shardsRe.FindStringSubmatch(line); matches != nil {
		d := m.diagnostics()
		d.ShardCasFail = parseUintList(matches[1])
		d.ShardSlotContended = parseUintList(matches[2])
	}
}

// parseUintList parses a comma-separated uint64 list; empty stays nil.
func parseUintList(s string) []uint64 {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]uint64, len(parts))
	for i, p := range parts {
		out[i], _ = strconv.ParseUint(p, 10, 64)
	}
	return out
}

// HasValidStats returns true if the metrics contain valid statistics
func (m *ParsedMetrics) HasValidStats() bool {
	return m.Produced > 0 || len(m.IntervalStats) > 0
}

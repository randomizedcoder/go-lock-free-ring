package integration_tests

import (
	"os"
	"testing"
	"time"
)

// loadFixture reads a committed log fixture from testdata/.
func loadFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(data)
}

// TestParseDiagnosticsPreP2Fixture pins backward compatibility (D3.1): a
// pre-Phase-2 log parses exactly as before — every legacy field present,
// Diagnostics nil.
func TestParseDiagnosticsPreP2Fixture(t *testing.T) {
	m, err := ParseOutput(loadFixture(t, "ring-pre-p2.log"))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	if m.Diagnostics != nil {
		t.Fatalf("pre-P2 fixture produced Diagnostics = %+v, want nil", m.Diagnostics)
	}
	if m.Produced == 0 || m.Consumed == 0 || m.Trimmed == 0 {
		t.Fatalf("legacy final stats missing: produced=%d consumed=%d trimmed=%d",
			m.Produced, m.Consumed, m.Trimmed)
	}
	if len(m.IntervalStats) == 0 {
		t.Fatal("pre-P2 fixture produced no interval stats")
	}
	if m.ShutdownDuration == 0 {
		t.Fatal("pre-P2 fixture produced no shutdown duration")
	}
}

// TestParseDiagnosticsPostP2Fixture pins the post-Phase-2 format: the
// diagnostic block fills every field with the fixture's exact values, and
// the appended [stats] trailing fields break nothing.
// assertU64 keeps the fixture-value checks linear — one call per field,
// no || chains (gocyclo).
func assertU64(t *testing.T, label string, got, want uint64) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %d, want %d", label, got, want)
	}
}

func TestParseDiagnosticsPostP2Fixture(t *testing.T) {
	m, err := ParseOutput(loadFixture(t, "ring-post-p2.log"))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	d := m.Diagnostics
	if d == nil {
		t.Fatal("post-P2 fixture produced no Diagnostics")
	}

	t.Run("Metrics", func(t *testing.T) {
		// Metrics: writes=10351 casFail=0 slotContended=0 staleSnap=0 fullRejected=0 reads=10351
		assertU64(t, "Writes", d.Writes, 10351)
		assertU64(t, "CasFail", d.CasFail, 0)
		assertU64(t, "SlotContended", d.SlotContended, 0)
		assertU64(t, "StaleSnap", d.StaleSnap, 0)
		assertU64(t, "FullRejected", d.FullRejected, 0)
		assertU64(t, "Reads", d.Reads, 10351)
	})
	t.Run("Drain", func(t *testing.T) {
		// Drain: wakes=300 idle=0 itemsP50=36 itemsP99=36 maxItems=37
		assertU64(t, "Wakes", d.Wakes, 300)
		assertU64(t, "IdleWakes", d.IdleWakes, 0)
		assertU64(t, "ItemsP50", uint64(d.ItemsP50), 36)
		assertU64(t, "ItemsP99", uint64(d.ItemsP99), 36)
		assertU64(t, "MaxItems", uint64(d.MaxItems), 37)
	})
	t.Run("Latency", func(t *testing.T) {
		// Latency ns: p50=5008203 p99=10569450 p999=10569450 max=10569450 n=10349
		assertU64(t, "LatencyP50Ns", d.LatencyP50Ns, 5008203)
		assertU64(t, "LatencyP99Ns", d.LatencyP99Ns, 10569450)
		assertU64(t, "LatencyP999Ns", d.LatencyP999Ns, 10569450)
		assertU64(t, "LatencyMaxNs", d.LatencyMaxNs, 10569450)
		assertU64(t, "LatencyN", d.LatencyN, 10349)
	})
	t.Run("Consumer", func(t *testing.T) {
		// Consumer: insertNs=4103358 trimNs=2390849 heapBytes=4054536 gcCount=1 gcPauseNs=408580
		assertU64(t, "InsertNs", d.InsertNs, 4103358)
		assertU64(t, "TrimNs", d.TrimNs, 2390849)
		assertU64(t, "HeapBytes", d.HeapBytes, 4054536)
		assertU64(t, "GCCount", d.GCCount, 1)
		assertU64(t, "GCPauseNs", d.GCPauseNs, 408580)
	})

	// Legacy fields still parse on the post-P2 log.
	if m.Produced == 0 || m.Consumed == 0 {
		t.Errorf("legacy final stats missing on post-P2 log: %+v", m)
	}
	if len(m.IntervalStats) == 0 {
		t.Fatal("post-P2 fixture produced no interval stats (trailing fields broke statsRe?)")
	}
}

// TestParseDiagnosticsGarbageSafe feeds malformed diagnostic lines: nothing
// may panic, and none of them may conjure a Diagnostics struct.
func TestParseDiagnosticsGarbageSafe(t *testing.T) {
	garbage := []string{
		"Metrics: writes=abc casFail=1 slotContended=0 staleSnap=0 fullRejected=0 reads=1",
		"Drain: wakes=300 idle=0 itemsP50=36 itemsP99",
		"Latency ns: p50= p99=1 p999=1 max=1 n=1",
		"Consumer: insertNs=1 trimNs=2 heapBytes=3 gcCount=4",
		"Metrics: writes=1",
		"Completely unrelated line with Metrics: in it",
		"",
	}
	for i, line := range garbage {
		m, err := ParseOutput(line)
		if err != nil {
			t.Fatalf("garbage[%d]: ParseOutput error: %v", i, err)
		}
		if m.Diagnostics != nil {
			t.Fatalf("garbage[%d] produced Diagnostics = %+v, want nil", i, m.Diagnostics)
		}
	}
}

// TestParseDiagnosticsAppendedFields pins the forward-compatibility rule the
// design froze: unanchored regexes must tolerate additional trailing
// fields (Phase 3+ may append more).
func TestParseDiagnosticsAppendedFields(t *testing.T) {
	log := "2026/12/25 18:13:12 Metrics: writes=7 casFail=1 slotContended=2 staleSnap=3 fullRejected=4 reads=7 newField=99\n" +
		"2026/12/25 18:13:12 Drain: wakes=10 idle=1 itemsP50=2 itemsP99=4 maxItems=5 futureKey=x\n" +
		"2026/12/25 18:13:12 Latency ns: p50=100 p99=200 p999=300 max=400 n=500 extra=1\n" +
		"2026/12/25 18:13:12 Consumer: insertNs=1 trimNs=2 heapBytes=3 gcCount=4 gcPauseNs=5 later=6\n" +
		"[stats] inserted=10 trimmed=0 rate=10.00 Mb/s btree=10 ring=0/128 produced=10 dropped=0 casFail=1 fullReject=0 idleWakes=1 newest=7\n"
	m, err := ParseOutput(log)
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	d := m.Diagnostics
	if d == nil {
		t.Fatal("appended-field log produced no Diagnostics")
	}
	assertU64(t, "Writes", d.Writes, 7)
	assertU64(t, "CasFail", d.CasFail, 1)
	assertU64(t, "SlotContended", d.SlotContended, 2)
	assertU64(t, "StaleSnap", d.StaleSnap, 3)
	assertU64(t, "FullRejected", d.FullRejected, 4)
	assertU64(t, "Reads", d.Reads, 7)
	assertU64(t, "Wakes", d.Wakes, 10)
	assertU64(t, "IdleWakes", d.IdleWakes, 1)
	assertU64(t, "ItemsP50", uint64(d.ItemsP50), 2)
	assertU64(t, "ItemsP99", uint64(d.ItemsP99), 4)
	assertU64(t, "MaxItems", uint64(d.MaxItems), 5)
	assertU64(t, "LatencyP50Ns", d.LatencyP50Ns, 100)
	assertU64(t, "LatencyP99Ns", d.LatencyP99Ns, 200)
	assertU64(t, "LatencyP999Ns", d.LatencyP999Ns, 300)
	assertU64(t, "LatencyMaxNs", d.LatencyMaxNs, 400)
	assertU64(t, "LatencyN", d.LatencyN, 500)
	assertU64(t, "InsertNs", d.InsertNs, 1)
	assertU64(t, "TrimNs", d.TrimNs, 2)
	assertU64(t, "HeapBytes", d.HeapBytes, 3)
	assertU64(t, "GCCount", d.GCCount, 4)
	assertU64(t, "GCPauseNs", d.GCPauseNs, 5)
	if len(m.IntervalStats) != 1 || m.IntervalStats[0].Inserted != 10 {
		t.Errorf("statsRe broke on appended fields: %+v", m.IntervalStats)
	}
}

// TestValidateIgnoresDiagnostics pins the D3.2 contract: Validate never
// reads Diagnostics — two metric sets differing only in Diagnostics must
// validate identically, byte for byte.
func TestValidateIgnoresDiagnostics(t *testing.T) {
	tc := TestCase{ID: "diag-ignore", Producers: 4, Rate: 10}
	base := &ParsedMetrics{
		IntervalStats:    []IntervalStat{{Inserted: 100, Rate: 40.0}},
		AverageRate:      40.0,
		DropRate:         0.5,
		ShutdownDuration: 100 * time.Millisecond,
	}
	withDiag := *base
	withDiag.Diagnostics = &Diagnostics{
		Writes: 100, CasFail: 42, LatencyP99Ns: 999, IdleWakes: 7,
	}

	a := Validate(tc, base, DefaultValidationConfig())
	b := Validate(tc, &withDiag, DefaultValidationConfig())

	if a.AllValid != b.AllValid || a.RateValid != b.RateValid ||
		a.DropRateValid != b.DropRateValid || a.ShutdownValid != b.ShutdownValid {
		t.Fatalf("verdicts differ: %+v vs %+v", a, b)
	}
	if a.RateMessage != b.RateMessage || a.DropRateMessage != b.DropRateMessage ||
		a.ShutdownMessage != b.ShutdownMessage {
		t.Fatalf("messages differ:\n%q\n%q", a.RateMessage, b.RateMessage)
	}
	if len(a.Messages) != len(b.Messages) {
		t.Fatalf("message lists differ: %v vs %v", a.Messages, b.Messages)
	}
}

// Command ring is the example application for the go-lock-free-ring
// library: producers push packets into a sharded ring buffer under a retry
// strategy while a single consumer drains them into a B-tree.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/btree"
	"github.com/pkg/profile"
	ring "github.com/randomizedcoder/go-lock-free-ring"
)

// Packet represents a network packet with sequence number and payload.
type Packet struct {
	Sequence uint64
	Data     *[]byte
	// EnqueuedAt is the UnixNano stamp taken immediately after a successful
	// write returns (D2.1). The consumer's latency histogram is the delta
	// against it. Overwritten on every pool reuse, so no reset is needed.
	EnqueuedAt int64
}

// Less implements btree.Item interface for sorting by sequence number.
func (p *Packet) Less(than btree.Item) bool {
	return p.Sequence < than.(*Packet).Sequence
}

// Command line flags
var (
	packetSize     = flag.Int("packetSize", 1450, "Packet payload size in bytes")
	rateMbps       = flag.Float64("rate", 10.0, "Target rate per producer in Mb/s")
	numProducers   = flag.Int("producers", 4, "Number of producer goroutines")
	ringSize       = flag.Int("ringSize", 0, "Ring capacity (0=auto-calculate; must be a power of 2)")
	ringShards     = flag.Int("ringShards", 4, "Number of ring shards (power of 2)")
	sizeMultiplier = flag.Float64("sizeMultiplier", 2.0, "Safety multiplier for auto ring size")
	btreeSizeFlag  = flag.Int("btreeSize", 2000, "Maximum packets in B-tree")
	btreeDegree    = flag.Int("btreeDegree", 32, "B-tree branching factor")
	frequencyMs    = flag.Int("frequency", 10, "Consumer wake interval (ms)")
	backoffDur     = flag.Duration("backoff", 10*time.Millisecond, "Backoff duration when ring full")
	maxRetries     = flag.Int("maxRetries", 10, "Write retries before backoff")
	maxBackoffs    = flag.Int("maxBackoffs", 100, "Max backoffs before dropping packet")
	statsInterval  = flag.Int("statsInterval", 1, "Stats logging interval (seconds)")
	duration       = flag.Duration("duration", 0, "Run duration (0=until signal)")
	profileFlag    = flag.String("profile", "", "Profiling mode (cpu, mem, allocs, heap, mutex, block, trace)")
	profilePath    = flag.String("profilepath", ".", "Profile output directory")
	debugLevel     = flag.Int("debugLevel", 3, "Log verbosity (0-7)")
	diagFlag       = flag.Bool("diag", true, "Enable diagnostic instrumentation (latency/drain histograms, ring metrics; -diag=false for A/B baseline)")
	readersFlag    = flag.Int("readers", 1, "Number of consumer reader goroutines, each owning a contiguous shard block (PLAN-PERFORMANCE-NEXT Phase A; requires -diag=false and must divide -ringShards; 1 = the exact single-consumer path)")

	// Strategy configuration flags
	strategyFlag      = flag.String("strategy", "SleepBackoff", "Retry strategy: SleepBackoff, NextShard, RandomShard, AdaptiveBackoff, SpinThenYield, Hybrid, Auto (producers ≤ 0.75×GOMAXPROCS → SpinThenYield, else AdaptiveBackoff)")
	gomaxprocsFlag    = flag.Int("gomaxprocs", 0, "Set GOMAXPROCS (0=use runtime default)")
	maxBackoffDur     = flag.Duration("maxBackoff", 10*time.Millisecond, "Maximum backoff duration for adaptive strategies")
	backoffMultiplier = flag.Float64("backoffMult", 2.0, "Backoff multiplier for exponential strategies")
)

// Global counters (atomic)
var (
	producedCount atomic.Uint64
	droppedCount  atomic.Uint64
	consumedCount atomic.Uint64
	trimmedCount  atomic.Uint64
)

// Object pools for zero-allocation hot path
var (
	bufPool *sync.Pool
	pktPool = &sync.Pool{
		New: func() any {
			return &Packet{}
		},
	}
)

// writeConfig holds the configuration for WriteWithBackoff
var writeConfig ring.WriteConfig

func main() {
	os.Exit(run())
}

// newRingFromFlags determines the ring size (auto-calculate or
// user-specified), validates the size flags, and constructs the ring. The
// returned packetSize is the validated uint64 form used by the stats path.
//
// The positiveUint64 guards are load-bearing: a negative value would wrap to
// ~2^64 and surface as an absurd allocation far from the flag (gosec G115),
// and validateFlags does not check ringSize, so this guard protects the
// user-specified path.
func newRingFromFlags() (*ring.ShardedRing, uint64, error) {
	actualRingSize := *ringSize
	if actualRingSize == 0 {
		actualRingSize = CalculateRingSize(*numProducers, *rateMbps, *packetSize,
			*frequencyMs, *sizeMultiplier, *ringShards)
		log.Printf("Ring size auto-calculated: %d (%d producers × %.1f Mb/s, %dms interval, %.1fx multiplier)",
			actualRingSize, *numProducers, *rateMbps, *frequencyMs, *sizeMultiplier)
	} else {
		log.Printf("Ring size: %d (user-specified)", actualRingSize)
	}
	ringSizeU, err := positiveUint64("ringSize", actualRingSize)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid ring size: %w", err)
	}
	ringShardsU, err := positiveUint64("ringShards", *ringShards)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid ring shards: %w", err)
	}
	r, err := ring.NewShardedRing(ringSizeU, ringShardsU)
	if err != nil {
		return nil, 0, err
	}
	packetSizeU, err := positiveUint64("packetSize", *packetSize)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid packetSize: %w", err)
	}
	return r, packetSizeU, nil
}

// run is main's body: returning an exit code (instead of os.Exit mid-body)
// lets the deferred signal-context and profiler cleanup run on every path —
// gocritic exitAfterDefer.
func run() int {
	flag.Parse()

	// Set GOMAXPROCS if specified
	if *gomaxprocsFlag > 0 {
		prev := runtime.GOMAXPROCS(*gomaxprocsFlag)
		log.Printf("GOMAXPROCS set to %d (was %d)", *gomaxprocsFlag, prev)
	} else {
		log.Printf("GOMAXPROCS: %d (default)", runtime.GOMAXPROCS(0))
	}

	// Resolve strategy (Auto encodes the measured collapse table as one
	// rule; the other values parse literally).
	strategy := resolveStrategyFlag(*strategyFlag, *numProducers)

	if err := validateFlags(); err != nil {
		log.Fatalf("Invalid flags: %v", err)
	}

	// Create the ring BEFORE any deferred cleanup (profiler, signal
	// context): a constructor failure must not exit past deferred
	// resources — gocritic exitAfterDefer.
	r, packetSizeU, err := newRingFromFlags()
	if err != nil {
		log.Fatalf("Failed to create ring: %v", err)
	}

	// Initialize buffer pool with configured packet size
	bufPool = &sync.Pool{
		New: func() any {
			b := make([]byte, *packetSize)
			// Fill with deterministic non-zero pattern
			for i := range b {
				b[i] = byte((i % 255) + 1)
			}
			return &b
		},
	}

	// Setup profiling (if requested)
	var prof interface{ Stop() }
	if *profileFlag != "" {
		prof = setupProfiler(*profileFlag, *profilePath)
		if prof != nil {
			defer prof.Stop()
		}
	}

	// Setup signal handling for graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Create B-tree
	tree := btree.New(*btreeDegree)
	treeLen := btreeLenFn(tree)

	// Layer 2 diagnostics (design §6): setupDiagnostics reads the flag,
	// enables the ring's Layer-1 metrics, and captures the memstats
	// baseline. -diag=false returns nil (pure A/B baseline).
	diag := setupDiagnostics(r)

	// Create write config with strategy
	writeConfig = ring.WriteConfig{
		Strategy:           strategy,
		MaxRetries:         *maxRetries,
		BackoffDuration:    *backoffDur,
		MaxBackoffs:        *maxBackoffs,
		MaxBackoffDuration: *maxBackoffDur,
		BackoffMultiplier:  *backoffMultiplier,
	}

	log.Printf("Starting: %d producers @ %.1f Mb/s, ring=%d/%d shards, strategy=%s, btree max=%d, consumer every %dms, readers=%d",
		*numProducers, *rateMbps, r.Cap(), *ringShards, strategy, *btreeSizeFlag, *frequencyMs, *readersFlag)

	var wg sync.WaitGroup

	// Start consumer FIRST (so it's ready when producers start)
	wg.Add(1)
	go consumer(ctx, &wg, r, tree, packetSizeU, diag)

	// Start producers
	var seq atomic.Uint64
	for i := 0; i < *numProducers; i++ {
		wg.Add(1)
		go producer(ctx, &wg, uint64(i), r, &seq)
	}

	// Handle duration or wait for signal
	if *duration > 0 {
		select {
		case <-time.After(*duration):
			log.Printf("Duration %v reached, shutting down...", *duration)
			stop()
		case <-ctx.Done():
			// Signal received before duration
		}
	} else {
		<-ctx.Done()
	}

	log.Println("Shutdown signal received, waiting for goroutines...")
	shutdownStart := time.Now()

	// Force exit after 10 seconds if graceful shutdown hangs
	shutdownTimeout := 10 * time.Second
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		shutdownDuration := time.Since(shutdownStart)
		if *profileFlag != "" {
			// Goroutine dump at shutdown whenever profiling is on (design
			// §7.4) — the runner only profiles degraded cells, so this is
			// what that machinery captures.
			writeGoroutineDump(*profilePath)
		}
		if diagEnabled {
			// Quiesced: all goroutines returned — safe for ReadMemStats and for
			// the snapshot's plain consumer-side fields.
			runtime.ReadMemStats(&diag.memEnd)
			diag.snap = r.Metrics().Snapshot()
		}
		log.Printf("Clean shutdown completed in %v", shutdownDuration)
	case <-time.After(shutdownTimeout):
		log.Printf("WARNING: Shutdown timed out after %v, forcing exit", shutdownTimeout)
		if *profileFlag != "" {
			// The hung-shutdown case is the dump's diagnostic payload: the
			// stacks below are what was still running.
			writeGoroutineDump(*profilePath)
		}
		// Nil diag: a timed-out shutdown may still have a live consumer, and
		// the consumer-owned plain fields must not be read concurrently.
		printFinalStats(treeLen, nil)
		return 1
	}

	// Print final stats
	printFinalStats(treeLen, diag)
	return 0
}

// producer generates packets at the configured rate and writes them to the ring.
func producer(ctx context.Context, wg *sync.WaitGroup, id uint64,
	r *ring.ShardedRing, seq *atomic.Uint64) {
	defer wg.Done()

	// Create writer with strategy resolved once at startup
	writer := ring.NewWriter(r, id, writeConfig)

	// Calculate pacing
	packetsPerSec := (*rateMbps * 1_000_000) / (8.0 * float64(*packetSize))
	intervalNanos := int64(float64(time.Second) / packetsPerSec)
	startTime := time.Now().UnixNano()
	var packetCount uint64

	if *debugLevel >= 5 {
		log.Printf("Producer %d: %.1f pkt/s, interval=%dns, strategy=%s",
			id, packetsPerSec, intervalNanos, writeConfig.Strategy)
	}

	for {
		select {
		case <-ctx.Done():
			if *debugLevel >= 4 {
				log.Printf("Producer %d: shutting down", id)
			}
			return
		default:
		}

		// Get from pools
		buf := bufPool.Get().(*[]byte)
		pkt := pktPool.Get().(*Packet)
		pkt.Sequence = seq.Add(1)
		pkt.Data = buf

		// Write using pre-resolved strategy (no switch on hot path)
		if !writer.Write(pkt) {
			// Failed after all retries - drop packet
			bufPool.Put(buf)
			pkt.Data = nil
			pktPool.Put(pkt)
			droppedCount.Add(1)
		} else {
			if diagEnabled {
				// Stamp on the success path producers already walk (D2.1): the
				// consumer measures from here, so latency = queueing + drain,
				// not pacing.
				pkt.EnqueuedAt = time.Now().UnixNano()
			}
			producedCount.Add(1)
		}

		// Pace to target rate
		packetCount++
		expectedTime := startTime + int64(packetCount)*intervalNanos
		// Busy-wait to the target time: sub-millisecond pacing needs more
		// precision than time.Sleep, and a Gosched here would add scheduler
		// jitter to the interval being measured. The body assignment is
		// elided by the compiler; it exists so the loop is not an empty
		// block (revive empty-block) while the condition stays the loop
		// condition (staticcheck QF1006).
		for time.Now().UnixNano() < expectedTime {
			_ = expectedTime
		}
	}
}

// btreeLenFn reports the B-tree population for the final report: the
// tree itself for the single-consumer path; for a reader fan-out each
// reader owns a tree, and the unique-sequence population is exactly
// consumed − trimmed (every insert adds one item, every trim removes one).
func btreeLenFn(tree *btree.BTree) func() int {
	if *readersFlag <= 1 {
		return tree.Len
	}
	return func() int {
		n := consumedCount.Load() - trimmedCount.Load()
		if n > uint64(math.MaxInt) { // bound the conversion (gosec G115)
			return math.MaxInt
		}
		return int(n)
	}
}

// consumer reads packets from the ring and inserts them into the B-tree.
// With -readers=1 (the default) this is the exact single-consumer path of
// record; with -readers>1 it delegates to consumerMulti and returns.
func consumer(ctx context.Context, wg *sync.WaitGroup,
	r *ring.ShardedRing, tree *btree.BTree, packetSize uint64, diag *runDiag) {
	defer wg.Done()
	if *readersFlag > 1 {
		consumerMulti(ctx, r, packetSize)
		return
	}

	ticker := time.NewTicker(time.Duration(*frequencyMs) * time.Millisecond)
	defer ticker.Stop()

	statsTicker := time.NewTicker(time.Duration(*statsInterval) * time.Second)
	defer statsTicker.Stop()

	var insertedThisPeriod, trimmedThisPeriod uint64
	lastStatsTime := time.Now()

	// trimOldest applies the rolling-window trim; split out so the diag
	// branch can time it without touching the loop body.
	trimOldest := func() {
		for tree.Len() > *btreeSizeFlag {
			oldest := tree.DeleteMin()
			if oldest != nil {
				pkt := oldest.(*Packet)
				bufPool.Put(pkt.Data)
				pkt.Data = nil
				pktPool.Put(pkt)
				trimmedThisPeriod++
				trimmedCount.Add(1)
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			// Graceful shutdown: drain remaining items from ring. The cmd-level
			// diagnostics deliberately do not instrument this path (shutdown
			// drain latency is not steady-state signal; ring-level metrics
			// still count the reads).
			drained := drainRing(r, tree)
			if *debugLevel >= 4 {
				log.Printf("Consumer: drained %d remaining items", drained)
			}
			return

		case <-ticker.C:
			// Single walk per wake. A drain-until-quota re-walk loop was
			// measured (PLAN-SHARD-SCALING.md B.1, declined): it does not
			// remove the producer backoff cycle on its own (the consumer is
			// asleep when shallow home shards fill), and with adequately
			// sized shards every suite cell needs at most one walk — the
			// loop only added consumer CPU that the retry-storming movers
			// needed (8-shard cells regressed 4–8% on 2 cores).
			items := r.ReadBatch(1000)
			var insertStart time.Time
			if diagEnabled {
				diag.consumer.wake(len(items))
				insertStart = time.Now()
			}
			for _, item := range items {
				pkt := item.(*Packet)
				if diagEnabled {
					diag.consumer.latency.record(time.Now().UnixNano() - pkt.EnqueuedAt)
				}
				tree.ReplaceOrInsert(pkt)
				insertedThisPeriod++
				consumedCount.Add(1)
			}
			if diagEnabled {
				diag.consumer.insertNs += time.Since(insertStart)
				trimStart := time.Now()
				trimOldest()
				diag.consumer.trimNs += time.Since(trimStart)
			} else {
				trimOldest()
			}

		case <-statsTicker.C:
			if *debugLevel >= 3 {
				now := time.Now()
				elapsed := now.Sub(lastStatsTime).Seconds()
				bytesThisPeriod := insertedThisPeriod * packetSize
				rateMbps := float64(bytesThisPeriod*8) / elapsed / 1_000_000

				// Trailing diag fields are appended so the pre-P2 format stays a
				// prefix (the integration parser's regexes are unanchored).
				diagSuffix := ""
				if diagEnabled {
					// Snapshot from the consumer goroutine that owns the plain
					// consumer-side fields — safe by construction.
					s := r.Metrics().Snapshot()
					var casFail uint64
					for _, sh := range s.Shards {
						casFail += sh.CasFailures
					}
					diagSuffix = fmt.Sprintf(" casFail=%d fullReject=%d idleWakes=%d",
						casFail, s.FullRejected, diag.consumer.idle)
				}
				log.Printf("[stats] inserted=%d trimmed=%d rate=%.2f Mb/s btree=%d ring=%d/%d produced=%d dropped=%d%s",
					insertedThisPeriod, trimmedThisPeriod, rateMbps,
					tree.Len(), r.Len(), r.Cap(),
					producedCount.Load(), droppedCount.Load(), diagSuffix)

				lastStatsTime = now
			}
			insertedThisPeriod = 0
			trimmedThisPeriod = 0
		}
	}
}

// periodCounters aggregates the per-reader insert/trim counts for the
// [stats] line. Readers publish once per wake (per-reader plain locals,
// one atomic add per wake — the same discipline as the ring's consumer
// metrics), never per item; the stats tick swaps the periods.
type periodCounters struct {
	inserted atomic.Uint64
	trimmed  atomic.Uint64
}

// consumerMulti fans one wake ticker out to -readers reader goroutines,
// each owning a contiguous shard block (PLAN-PERFORMANCE-NEXT A.2; the
// wake-cadence model is preserved: N reader capacities per wake). Each
// reader inserts into its own B-tree, so the drain walk and the payload
// insert parallelize together; the [stats] btree= value is the
// consumed−trimmed population (sequences are unique, so it equals the
// sum of the per-reader tree lengths without touching tree internals
// concurrently).
func consumerMulti(ctx context.Context, r *ring.ShardedRing, packetSize uint64) {
	n := *readersFlag
	signals := make([]chan struct{}, n)
	var period periodCounters
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		rd, err := r.NewReader(i, n)
		if err != nil {
			log.Fatalf("NewReader(%d, %d): %v", i, n, err)
		}
		signals[i] = make(chan struct{}, 1)
		wg.Add(1)
		go readerGoroutine(ctx, &wg, rd, signals[i], &period)
	}

	ticker := time.NewTicker(time.Duration(*frequencyMs) * time.Millisecond)
	defer ticker.Stop()
	statsTicker := time.NewTicker(time.Duration(*statsInterval) * time.Second)
	defer statsTicker.Stop()
	lastStatsTime := time.Now()

	for {
		select {
		case <-ctx.Done():
			// Each reader drains its own block on shutdown (the multi-path
			// mirror of drainRing), then we join before the parent WaitGroup.
			wg.Wait()
			return
		case <-ticker.C:
			// Signal every reader; a still-busy reader coalesces (its
			// buffered slot is full) — the same tick-coalescing the single
			// path gets from the runtime's ticker channel.
			for _, ch := range signals {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		case <-statsTicker.C:
			if *debugLevel >= 3 {
				now := time.Now()
				elapsed := now.Sub(lastStatsTime).Seconds()
				inserted := period.inserted.Swap(0)
				trimmed := period.trimmed.Swap(0)
				rateMbps := float64(inserted*packetSize*8) / elapsed / 1_000_000
				btreeTotal := consumedCount.Load() - trimmedCount.Load()
				log.Printf("[stats] inserted=%d trimmed=%d rate=%.2f Mb/s btree=%d ring=%d/%d produced=%d dropped=%d",
					inserted, trimmed, rateMbps, btreeTotal, r.Len(), r.Cap(),
					producedCount.Load(), droppedCount.Load())
				lastStatsTime = now
			}
		}
	}
}

// readerGoroutine drains its reader's shard block on every signal and
// inserts into its own B-tree (unique sequences, so insert/trim counts
// exactly track the tree population).
func readerGoroutine(ctx context.Context, wg *sync.WaitGroup,
	rd *ring.ShardedRingReader, signal <-chan struct{}, period *periodCounters) {
	defer wg.Done()
	tree := btree.New(*btreeDegree)
	var insertedLocal, trimmedLocal uint64

	publish := func() {
		if insertedLocal > 0 {
			period.inserted.Add(insertedLocal)
			insertedLocal = 0
		}
		if trimmedLocal > 0 {
			period.trimmed.Add(trimmedLocal)
			trimmedLocal = 0
		}
	}

	for {
		select {
		case <-ctx.Done():
			for {
				items := rd.ReadBatch(1000)
				if len(items) == 0 {
					break
				}
				for _, item := range items {
					pkt := item.(*Packet)
					tree.ReplaceOrInsert(pkt)
					consumedCount.Add(1)
				}
			}
			publish()
			return
		case <-signal:
			items := rd.ReadBatch(1000)
			for _, item := range items {
				pkt := item.(*Packet)
				tree.ReplaceOrInsert(pkt)
				insertedLocal++
				consumedCount.Add(1)
			}
			for tree.Len() > *btreeSizeFlag {
				oldest := tree.DeleteMin()
				if oldest == nil {
					break
				}
				pkt := oldest.(*Packet)
				bufPool.Put(pkt.Data)
				pkt.Data = nil
				pktPool.Put(pkt)
				trimmedLocal++
				trimmedCount.Add(1)
			}
			publish()
		}
	}
}

// drainRing reads all remaining items from the ring into the B-tree.
func drainRing(r *ring.ShardedRing, tree *btree.BTree) int {
	total := 0
	for {
		items := r.ReadBatch(1000)
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			pkt := item.(*Packet)
			tree.ReplaceOrInsert(pkt)
			consumedCount.Add(1)
			total++
		}
	}
	return total
}

// CalculateRingSize computes optimal ring size based on traffic parameters.
// Returns the calculated size rounded up to the next power of 2, minimum 64.
func CalculateRingSize(producers int, rateMbps float64, packetSize int,
	frequencyMs int, sizeMultiplier float64, ringShards int) int {
	if producers <= 0 || rateMbps <= 0 || packetSize <= 0 || frequencyMs <= 0 {
		return 64 // minimum
	}

	// Packets per second per producer
	packetsPerSecPerProducer := (rateMbps * 1_000_000) / (8.0 * float64(packetSize))

	// Total packets per second from all producers
	totalPacketsPerSec := packetsPerSecPerProducer * float64(producers)

	// Packets that accumulate between consumer wakes
	consumerIntervalSec := float64(frequencyMs) / 1000.0
	packetsPerInterval := totalPacketsPerSec * consumerIntervalSec

	// Apply safety multiplier
	targetSize := packetsPerInterval * sizeMultiplier

	// Minimum size
	if targetSize < 64 {
		targetSize = 64
	}

	total := nextPowerOf2(int(math.Ceil(targetSize)))

	// Per-shard depth floor: a stay-on-shard producer writes to one home
	// shard, so that shard alone must absorb the producer's arrivals
	// between wakes (with the safety multiplier). Sizing only the total
	// divides it across shards and collapses depth — the 64-shard
	// collapse ran 1024 slots over 64 shards: 16-deep home shards,
	// sustained ≈ liveCapacity/BackoffDuration (PLAN-SHARD-SCALING.md).
	// Where shards ≤ producers the floor never binds and behavior is
	// unchanged.
	if ringShards > 0 {
		perShard := packetsPerSecPerProducer * consumerIntervalSec * sizeMultiplier
		depthFloor := nextPowerOf2(int(math.Ceil(perShard)))
		if floor := depthFloor * ringShards; floor > total {
			total = floor
		}
	}

	return total
}

// nextPowerOf2 returns the smallest power of 2 >= n.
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
	n |= n >> 32
	return n + 1
}

// validateFlags checks that all flags have valid values.
func validateFlags() error {
	if *packetSize <= 0 {
		return fmt.Errorf("packetSize must be positive")
	}
	if *rateMbps <= 0 {
		return fmt.Errorf("rate must be positive")
	}
	if *numProducers <= 0 {
		return fmt.Errorf("producers must be positive")
	}
	if *ringShards <= 0 {
		return fmt.Errorf("ringShards must be positive")
	}
	if *btreeSizeFlag <= 0 {
		return fmt.Errorf("btreeSize must be positive")
	}
	if *frequencyMs <= 0 {
		return fmt.Errorf("frequency must be positive")
	}
	if *sizeMultiplier <= 0 {
		return fmt.Errorf("sizeMultiplier must be positive")
	}
	// Phase A.2: readers>1 fans out to ShardedRingReader goroutines over
	// contiguous blocks. The block partition needs readers | ringShards;
	// the diagnostic instrumentation is single-consumer by design
	// (DESIGN §6.2), so it cannot follow a fan-out.
	if *readersFlag < 1 {
		return fmt.Errorf("readers must be >= 1, got %d", *readersFlag)
	}
	if *readersFlag > 1 {
		if *readersFlag > *ringShards {
			return fmt.Errorf("readers (%d) cannot exceed ringShards (%d)", *readersFlag, *ringShards)
		}
		if *ringShards%*readersFlag != 0 {
			return fmt.Errorf("readers (%d) must divide ringShards (%d) evenly",
				*readersFlag, *ringShards)
		}
		if *diagFlag {
			return fmt.Errorf("-diag cannot follow a reader fan-out: the diagnostic " +
				"instrumentation is single-consumer by design (DESIGN §6.2); pass -diag=false")
		}
	}
	return nil
}

// positiveUint64 converts a positive int flag to uint64 with the guard in
// the same function: a negative value would wrap to ~2^64 and surface as an
// absurd size far from the flag (gosec G115 flags exactly this conversion
// when the bound is not visible).
func positiveUint64(name string, v int) (uint64, error) {
	if v <= 0 {
		return 0, fmt.Errorf("%s must be positive, got %d", name, v)
	}
	return uint64(v), nil
}

// resolveStrategyFlag maps the -strategy flag to a strategy. "Auto"
// resolves from the machine shape (see resolveAutoStrategy) and logs
// the rule inputs; anything else parses literally.
func resolveStrategyFlag(flagValue string, numProducers int) ring.RetryStrategy {
	if strings.EqualFold(flagValue, "auto") {
		strategy, reason := resolveAutoStrategy(numProducers, runtime.GOMAXPROCS(0))
		log.Printf("Using retry strategy: %s (strategy=Auto: %s)", strategy, reason)
		return strategy
	}
	strategy, err := parseStrategy(flagValue)
	if err != nil {
		log.Fatalf("Invalid strategy: %v", err)
	}
	log.Printf("Using retry strategy: %s", strategy)
	return strategy
}

// parseStrategy converts a string flag to ring.RetryStrategy
func parseStrategy(s string) (ring.RetryStrategy, error) {
	switch strings.ToLower(s) {
	case "sleepbackoff", "sleep":
		return ring.SleepBackoff, nil
	case "nextshard", "next":
		return ring.NextShard, nil
	case "randomshard", "random":
		return ring.RandomShard, nil
	case "adaptivebackoff", "adaptive":
		return ring.AdaptiveBackoff, nil
	case "spinthenyield", "spin", "yield":
		return ring.SpinThenYield, nil
	case "hybrid":
		return ring.Hybrid, nil
	default:
		return ring.SleepBackoff, fmt.Errorf("unknown strategy: %s (valid: SleepBackoff, NextShard, RandomShard, AdaptiveBackoff, SpinThenYield, Hybrid, Auto)", s)
	}
}

// autoSTYRatio is the producers/GOMAXPROCS ratio at and below which
// strategy=Auto selects SpinThenYield. A conservative interpolation of
// the measured collapse table: STY held at 16/24 (0.67) and collapsed at
// 32/24 (1.33) and 16/8 (2.0) on homogeneous classes; the heterogeneous
// Apple class collapsed already at 16/15 (1.07). PLAN-PERFORMANCE-NEXT
// Phase C.2 pins the boundary on 24t and Apple before the constant is
// trusted.
const autoSTYRatio = 0.75

// resolveAutoStrategy implements the strategy=Auto rule: producers at or
// below autoSTYRatio × GOMAXPROCS → SpinThenYield (the undersubscribed
// machine can afford spinning, so take the latency win), otherwise
// AdaptiveBackoff (spinners compete with producers for cores once
// oversubscribed; AdaptiveBackoff holds the ceiling). The returned reason
// string carries the rule inputs so the choice is auditable from logs.
func resolveAutoStrategy(numProducers, gomaxprocs int) (ring.RetryStrategy, string) {
	if gomaxprocs < 1 {
		gomaxprocs = 1
	}
	ratio := float64(numProducers) / float64(gomaxprocs)
	if ratio <= autoSTYRatio {
		return ring.SpinThenYield, fmt.Sprintf("producers=%d ≤ %.2f×GOMAXPROCS=%d (ratio %.2f)",
			numProducers, autoSTYRatio, gomaxprocs, ratio)
	}
	return ring.AdaptiveBackoff, fmt.Sprintf("producers=%d > %.2f×GOMAXPROCS=%d (ratio %.2f)",
		numProducers, autoSTYRatio, gomaxprocs, ratio)
}

// setupProfiler initializes the requested profiler.
func setupProfiler(mode, path string) interface{ Stop() } {
	var p func(*profile.Profile)
	switch mode {
	case "cpu":
		p = profile.CPUProfile
	case "mem":
		p = profile.MemProfile
	case "allocs":
		p = profile.MemProfileAllocs
	case "heap":
		p = profile.MemProfileHeap
	case "rate":
		p = profile.MemProfileRate(2048)
	case "mutex":
		p = profile.MutexProfile
	case "block":
		p = profile.BlockProfile
	case "thread":
		p = profile.ThreadcreationProfile
	case "trace":
		p = profile.TraceProfile
	default:
		log.Printf("Unknown profile mode: %s", mode)
		return nil
	}
	return profile.Start(profile.ProfilePath(path), profile.NoShutdownHook, p)
}

// printFinalStats outputs the final statistics, followed by the Layer-2
// diagnostic block when diag carries quiesced data. diag is nil when
// diagnostics are disabled (-diag=false) or when shutdown timed out (a
// live consumer owns those fields — see the shutdown-timeout path).
// printFinalStats reports the run summary. treeLen reports the B-tree
// population: tree.Len for the single-consumer path, or the
// consumed−trimmed derivation for a reader fan-out (see consumerMulti).
func printFinalStats(treeLen func() int, diag *runDiag) {
	produced := producedCount.Load()
	dropped := droppedCount.Load()
	consumed := consumedCount.Load()
	trimmed := trimmedCount.Load()

	total := produced + dropped
	dropRate := 0.0
	if total > 0 {
		dropRate = float64(dropped) / float64(total) * 100
	}

	log.Println("=== Final Statistics ===")
	log.Printf("Produced: %d", produced)
	log.Printf("Dropped:  %d (%.2f%%)", dropped, dropRate)
	log.Printf("Consumed: %d", consumed)
	log.Printf("Trimmed:  %d", trimmed)
	log.Printf("BTree final size: %d", treeLen())

	if diag == nil || diag.consumer == nil {
		return
	}
	for _, line := range strings.Split(formatDiagStats(diag.consumer, diag.snap, diag.memStart, diag.memEnd), "\n") {
		log.Println(line)
	}
}

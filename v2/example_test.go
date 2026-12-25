// example_test.go compiles against the exported API only (package ring_test,
// P6.4): the Quick Start below is what pkg.go.dev renders, so it doubles as a
// contract that the documented surface actually builds.
package ring_test

import (
	"context"
	"fmt"
	"time"

	ring "github.com/randomizedcoder/go-lock-free-ring/v2"
)

// ExampleNewShardedRing is the README Quick Start: multiple producers write,
// a single consumer drains in batches.
func ExampleNewShardedRing() {
	r, err := ring.NewShardedRing(1024, 8)
	if err != nil {
		fmt.Println("ring creation failed:", err)
		return
	}

	// Producers (any number of goroutines) write; here two producers
	// with different IDs may map to different shards.
	r.Write(1, "packet-1")
	r.Write(2, "packet-2")
	r.Write(1, "packet-3")

	// The single consumer drains in batches (one goroutine only — see
	// the package doc's single-consumer contract).
	batch := r.ReadBatch(8)
	fmt.Println("read", len(batch), "items")
	// Output: read 3 items
}

// ExampleNewRing is the v2 headline: a typed instantiation gives
// compile-time safety — no type assertions on read, and value payloads stop
// boxing (the P6.3 decision record measured −11% pointers / −43.5% values).
func ExampleNewRing() {
	r, err := ring.NewRing[uint64](1024, 8)
	if err != nil {
		fmt.Println("ring creation failed:", err)
		return
	}

	r.Write(1, 42) // the value type is part of the ring's type
	r.Write(2, 7)

	v, ok := r.TryRead() // v is uint64 — no assertion needed
	fmt.Println("first:", v, ok)
	// Output: first: 42 true
}

// ExampleShardedRing_TryRead reads one item at a time; false means the ring
// is momentarily empty, not closed (there is no close).
func ExampleShardedRing_TryRead() {
	r, _ := ring.NewShardedRing(64, 4)

	r.Write(7, "hello")
	if v, ok := r.TryRead(); ok {
		fmt.Println(v)
	}
	if _, ok := r.TryRead(); !ok {
		fmt.Println("empty")
	}
	// Output:
	// hello
	// empty
}

// ExampleShardedRing_ReadBatchInto is the zero-alloc consumption pattern:
// reuse a buffer (directly, or via sync.Pool) across batches.
func ExampleShardedRing_ReadBatchInto() {
	r, _ := ring.NewShardedRing(64, 4)

	for i := 0; i < 5; i++ {
		r.Write(0, i) // one producer: FIFO order is guaranteed
	}

	buf := make([]any, 0, 16)
	buf = r.ReadBatchInto(buf, 3) // first batch
	fmt.Println("first:", buf)

	buf = r.ReadBatchInto(buf[:0], 3) // reused
	fmt.Println("rest:", len(buf))
	// Output:
	// first: [0 1 2]
	// rest: 2
}

// ExampleNewWriter shows the recommended producer: the retry strategy is
// resolved once, so per-call overhead is a single indirect call.
func ExampleNewWriter() {
	r, _ := ring.NewShardedRing(64, 4)
	w := ring.NewWriter(r, 1, ring.DefaultWriteConfig())

	w.Write("first")
	w.Write("second")

	n := 0
	for {
		if _, ok := r.TryRead(); !ok {
			break
		}
		n++
	}
	fmt.Println(n)
	// Output: 2
}

// ExampleShardedRing_WriteWithBackoffContext bounds how long a persistently
// full ring can stall a producer (WriteWithBackoff with MaxBackoffs: 0
// blocks forever by design).
func ExampleShardedRing_WriteWithBackoffContext() {
	r, _ := ring.NewShardedRing(64, 4)

	// A budget for a ring that may be full: gives up (returns false) when
	// the budget expires instead of blocking forever.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Not full: succeeds immediately, well within the budget.
	if r.WriteWithBackoffContext(ctx, 1, "ok", ring.DefaultWriteConfig()) {
		fmt.Println("wrote")
	}
	// Output: wrote
}

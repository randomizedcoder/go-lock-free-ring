// randomness for the retry strategies (RandomShard selection and
// AdaptiveBackoff/Hybrid jitter).
//
// The seed comes from crypto/rand — gosec's G404 correctly pushes code away
// from math/rand, and a predictable stream would let cooperating writers
// correlate their backoffs. The stream itself is the splitmix64 finalizer
// over a shared atomic counter: race-free, ~2ns per call, no mutex and no
// per-goroutine state, and consecutive counter values avalanche to
// uncorrelated outputs. Only the seed costs a syscall — one per process, in
// init — because every use site sits on a retry/backoff path where the next
// operation is a time.Sleep anyway.

package ring

import (
	"crypto/rand"
	"encoding/binary"
	"sync/atomic"
	"time"
)

// rngCounter is the shared stream position for nextRandom.
var rngCounter atomic.Uint64

func init() {
	var seed [8]byte
	if _, err := rand.Read(seed[:]); err != nil {
		// No OS entropy at startup: a time-based seed still decorrelates
		// runs; splitmix64's stream quality is unaffected.
		rngCounter.Store(uint64(time.Now().UnixNano()))
		return
	}
	rngCounter.Store(binary.LittleEndian.Uint64(seed[:]))
}

// nextRandom returns the next pseudo-random uint64 from the shared stream.
func nextRandom() uint64 {
	z := rngCounter.Add(1)
	// splitmix64 finalizer (bijective, full avalanche).
	z ^= z >> 30
	z *= 0xbf58476d1ce4e5b9
	z ^= z >> 27
	z *= 0x94d049bb133111eb
	z ^= z >> 31
	return z
}

// nextJitter returns a uniform jitter factor in [0.75, 1.25).
func nextJitter() float64 {
	// 53 random bits — float64 mantissa precision — mapped to [0, 1).
	return 0.75 + float64(nextRandom()>>11)/float64(1<<53)*0.5
}

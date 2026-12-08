# Go High-Performance Memory & Cache-Line Alignment Skill

## 1. Core Mechanical Sympathy Rules

1. **64-Byte Cache Line Granularity:** Modern CPUs fetch memory in **64-byte** cache lines (512 bits). Any read/write loads the entire 64-byte line.
2. **Prevent Split-Line Penalties:** Structs larger than 64 bytes must be padded to a multiple of 64 bytes (`128`, `192`, `256` bytes) and aligned at 64-byte boundaries so array elements never straddle two cache lines.
3. **Eliminate Internal Padding:** Order struct fields from largest alignment to smallest (`uint64` -> `uint32` -> `uint16` -> `uint8`) to prevent compiler-inserted hidden padding.
4. **Zero-GC-Scan (`noscan`):** Avoid Go pointers (`*T`, `string`, `slice`, `interface{}`) inside hot-path structs and pools. Use `uint32` indices instead of pointers so the Go Garbage Collector skips scanning the backing arrays ($O(1)$ GC overhead).

---

## 2. Compile-Time Layout Verification

Go lacks `static_assert`. Always enforce struct sizes, cache-line multiples, and field offsets at compile time using `unsafe.Sizeof` and `unsafe.Offsetof`:

```go
package memory

import "unsafe"

const CacheLineSize = 64

// Exact size assertion (must equal 64 bytes)
const (
	_ = uint(64 - unsafe.Sizeof(Order{}))
	_ = uint(unsafe.Sizeof(Order{}) - 64)
)

// Multiple of 64-byte assertion (for structs > 64 bytes, e.g., 128, 192)
var _ [-(unsafe.Sizeof(LargeOrder{}) % CacheLineSize)]byte

// Exact field offset assertion (verify cold fields start on Cache Line 1)
const (
	_ = uint(64 - unsafe.Offsetof(LargeOrder{}.ColdStart))
	_ = uint(unsafe.Offsetof(LargeOrder{}.ColdStart) - 64)
)
```

---

## 3. Struct Layout Patterns

### Pattern A: Single Cache-Line Hot Object (64 Bytes)
Pack all hot fields into the first 64 bytes and pad the remainder.

```go
type Order struct {
	OrderID   uint64   // offset 0  (8B)
	PriceTick uint64   // offset 8  (8B)
	Qty       uint32   // offset 16 (4B)
	NextIdx   uint32   // offset 20 (4B) - pool index, NOT *Order
	PrevIdx   uint32   // offset 24 (4B)
	Side      uint8    // offset 28 (1B)
	_         [35]byte // offset 29..63 (explicit padding to 64B)
}
```

### Pattern B: Hot/Cold Splitting (> 64 Bytes)
Isolate frequently accessed fields in Cache Line 0 (`0..63`) and infrequently accessed metadata in Cache Line 1 (`64..127`). When linear scanning accesses only hot fields, Cache Line 1 is never fetched into L1 cache.

```go
type LargeOrder struct {
	// --- Cache Line 0: Hot Path (0..63B) ---
	PriceTick uint64   // offset 0  (8B)
	Qty       uint32   // offset 8  (4B)
	NextIdx   uint32   // offset 12 (4B)
	Side      uint8    // offset 16 (1B)
	_         [47]byte // offset 17..63 (isolate hot from cold)

	// --- Cache Line 1: Cold Path (64..127B) ---
	ColdStart     uint64   // offset 64 (8B)
	AccountID     uint64   // offset 72 (8B)
	ClientOrderID [32]byte // offset 80 (32B)
	CreatedAt     int64    // offset 112 (8B)
	_             [8]byte  // offset 120..127 (align total to 128B)
}
```

### Pattern C: False-Sharing Isolation (Multi-Core Concurrency)
Separate independent atomic variables written by different goroutines onto distinct 64-byte cache lines to prevent MESI cache-line ping-pong.

```go
type PaddedCounters struct {
	ProducerCount atomic.Uint64            // offset 0
	_             [CacheLineSize - 8]byte  // 56B pad
	ConsumerCount atomic.Uint64            // offset 64
	_             [CacheLineSize - 8]byte  // 56B pad -> total 128B
}
```

---

## 4. Guaranteed 64-Byte Slice Allocation

When allocating contiguous slices (`[]T`), enforce a 64-byte aligned starting memory address:

```go
func NewAlignedSlice[T any](capacity int) []T {
	raw := make([]T, capacity+1)
	baseAddr := uintptr(unsafe.Pointer(&raw[0]))
	offset := (CacheLineSize - (baseAddr % CacheLineSize)) % CacheLineSize
	if offset == 0 {
		return raw[:capacity]
	}
	alignedPtr := (*T)(unsafe.Add(unsafe.Pointer(&raw[0]), offset))
	return unsafe.Slice(alignedPtr, capacity)
}
```

---

## 5. High-Density Scanning & O(1) Mutations: SoA + Sparse Set

For analytics, risk engines, and batch scanning (100K+ records), replace pointer slices (`[]*Order`) with **Structure of Arrays (SoA)** paired with a **Sparse Set** (`handleToDense` / `denseToHandle` + Swap-and-Pop):

- **Cache Density:** 8 `uint64` prices fit into a single 64-byte cache line (100% utilization, zero cold data pollution).
- **O(1) Add & Cancel:** Maintain an embedded `uint32` free list for external stable handles, and swap the last dense element into cancelled slots to keep active arrays contiguous with zero holes.
- **Zero Pointers:** All backing slices (`[]uint64`, `[]uint32`, `[]uint8`) contain scalar primitives, completely bypassing Go GC mark scanning.

---

## 6. Concurrency Architecture: Single-Writer + Lock-Free SPSC Ring Buffer

Never place fine-grained `sync.Mutex` locks inside SoA or index pools. Instead:

1. **Single-Writer Principle:** Pin one dedicated consumer goroutine to an OS thread via `runtime.LockOSThread()` to own all mutations to the store without locks.
2. **Lock-Free SPSC Ring Buffer:**
   - Isolate `head` (Producer) and `tail` (Consumer) onto separate 64-byte cache lines.
   - Cache remote indices locally (`cachedTail`, `cachedHead`) to avoid cross-core atomic loads on every operation.
   - Use **Batch Draining** (`DrainBatch`): consume up to $N$ commands linearly and execute a single `tail.Store()` at the end of the batch to amortize memory barrier costs (achieving 30M–65M+ ops/sec on a single core).

---

## 7. Implementation Checklist

- [ ] Are hot structs sized to `64` bytes or an exact multiple (`128`, `192`)?
- [ ] Are fields ordered from largest (`8B`) to smallest (`1B`)?
- [ ] Are compile-time `unsafe.Sizeof` / `unsafe.Offsetof` assertions present?
- [ ] Have all internal pointers (`*T`, `string`, `[]byte`) been replaced with `uint32` indices or fixed `[N]byte` arrays?
- [ ] Are cross-goroutine atomic hot spots separated by `[56]byte` padding?
- [ ] Is the hot data structure owned by a single-writer thread fed via a batched lock-free ring buffer?

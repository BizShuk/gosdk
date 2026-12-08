---
name: golang-advanced-structure
description: Design, implement, and explain Data-Oriented Design (DOD) and zero-GC advanced data structures in Go, including Open-Addressing Flat Hash Maps, Backward-Shift Deletion, Coalesced Hashing, Generational Index Pools, Sparse Sets, and Parallel 1D Flat Slices (SoA). Use when the user asks to learn, design, compare, or implement low-latency, pointer-free, cache-friendly data structures in Go or asks about memory layout diagrams, ABA handle safety, or columnar SoA patterns.
user-invocable: true
disable-model-invocation: true
metadata:
    source: https://github.com/BizShuk/gosdk
---

# Go-Learn Advanced Data Structure

Guide the design, explanation, and Go implementation of Data-Oriented Design (DOD) and zero-GC-scan data structures that eliminate pointer chasing, heap allocations, and garbage collection overhead.

## When to Use

- Explaining or implementing Open-Addressing Flat Hash Maps (Linear Probing, Backward-Shift Deletion, Coalesced Hashing) in Go
- Designing pointer-free (`noscan`) Parallel 1D Flat Slices (Structure of Arrays / SoA) or flattened 1D grids instead of pointer-heavy 2D slices (`[][]T`)
- Implementing Generational Index Pools (`Handle` bit-packing) to prevent ABA stale-handle bugs in reused array slots
- Building Sparse Sets with Swap-and-Pop for $O(1)$ lookup/deletion alongside contiguous, hole-free iteration
- Comparing Row-Based (AoS), Column-Based (SoA), and OLAP columnar storage models with Markdown memory layout diagrams

## Steps

### 1. Frame the Explanation with Memory Layout Diagrams

Whenever introducing or comparing a data structure, lead with a visual memory layout diagram (Markdown tables showing array indices, offsets, cache-line packing, and state transitions before/after operations) paired with Traditional Chinese explanations and standard English terminology.

- Contrast traditional pointer-based heap structures (`std::unordered_map`, `[]*T`, `[][]T`) against contiguous flat arrays.
- Highlight how data packs into 64-byte CPU cache lines and how avoiding pointers keeps allocations marked `noscan` by the Go runtime.

### 2. Select the Right Zero-GC Data Structure

Match the workload's access and mutation requirements to the appropriate pointer-free structure:

- **Arbitrary 64-bit Key Lookup (High-Churn / High Cancel Rate):** Use an **Open-Addressing Flat Hash Map** with power-of-2 capacity (`idx & mask`), 16-byte slots (4 slots per 64B cache line), and **Backward-Shift Deletion** to avoid tombstone degradation.
- **Strict $O(1)$ Deletion on Timestamp / Collision Chains:** Use **Coalesced Hashing (Intrusive Index Chaining)** with parallel `prev []uint32` and `next []uint32` flat slices so collided elements relink in constant time without scanning unrelated keys.
- **Safe External References to Reused Pool Slots:** Use a **Generational Index Pool** packing a 32-bit `Generation` and 32-bit `Index` into a `uint64` `Handle` (`(gen << 32) | idx`), incrementing `gen` on `Free` to reject stale handles (ABA safety).
- **Fast Random Lookup + Full Linear Scans:** Use a **Sparse Set** (`sparse []uint32`, `dense []uint32`, plus parallel SoA payload slices) with **Swap-and-Pop** on delete so `0 .. count-1` remains 100% hole-free.

### 3. Enforce Go Zero-GC and Memory Rules in Code

When writing Go implementations, strictly apply these invariants:

- **Zero Pointers on Hot Paths:** Never embed pointers, `string`, `interface{}`, or nested slices (`[][]T`) inside hot-path structs or pool arrays. Use fixed-size arrays (`[16]byte`) or `uint32` indices with `math.MaxUint32` as `NullIndex`.
- **Parallel 1D Slices over 2D Slices:** Replace `[][]Slot` (which creates an outer array of 24-byte slice headers containing heap pointers) with parallel 1D slices (`keys []uint64`, `next []uint32`, `prev []uint32`) or a single linearized 1D grid indexed via `(bucket << shift) + offset`.
- **Compile-Time Layout Assertions:** Lock struct sizes and field offsets with zero-cost compile-time checks (`const _ = uint(64 - unsafe.Sizeof(T{}))`).
- **Single-Writer Concurrency:** Avoid mutexes around Swap-and-Pop or Backward-Shift structures; mutate exclusively from a single goroutine fed by a lock-free SPSC ring buffer.

### 4. Provide Actionable Trade-Offs and Next Steps

Conclude explanations with a concise trade-off table (memory footprint, cache line density, worst-case vs. amortized complexity, ordering guarantees) and offer targeted follow-up directions (such as combining structures, writing benchmarks, or inspecting existing structs).

## Gotchas

- **Go 2D slices (`[][]T`) are hidden pointer arrays:** Each inner slice header contains a `Data` pointer, forcing Go GC to scan the outer slice and causing pointer chasing. Always flatten into 1D slices.
- **Tombstones degrade under high cancellation:** In workloads with heavy deletions (such as order books), tombstone markers inflate the effective load factor and force periodic rehashes. Prefer Backward-Shift Deletion or Intrusive Index Chaining.
- **Unbounded IDs in Sparse Sets:** Never index `sparse[]` directly with raw 64-bit timestamps or global IDs. Map sparse 64-bit keys to bounded `uint32` pool indices via a Flat Hash Map first.
- **Swap-and-Pop breaks insertion order:** Moving the tail element into a deleted slot destroys FIFO order. When strict time priority is required, use an intrusive doubly linked list (`prevIdx`, `nextIdx`) inside a fixed index pool instead.

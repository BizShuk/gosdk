---
name: golang-performance
description: >
    Design and optimize high-throughput, low-latency Go systems — CPU cache-line
    alignment (64-byte), zero-GC-scan index pools, Structure of Arrays (SoA),
    and lock-free SPSC ring buffers.
user-invocable: true
disable-model-invocation: true
metadata:
    source: https://github.com/BizShuk/gosdk
---

# golang-performance

High-throughput, low-latency Go performance engineering playbook.

Load **only** the chapter that matches the task.

| Chapter | Load when |
| ------- | --------- |
| [memory-cacheline.md](references/memory-cacheline.md) | 64-byte cache-line alignment, hot/cold splitting, false-sharing padding, `noscan` pools, SoA + Sparse Set, lock-free SPSC ring buffers |

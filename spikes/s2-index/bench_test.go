package index

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

// Put is two index writes (intent, fill-in) plus Claim's one: three bbolt
// transactions with an fsync each, unless Batch coalesces concurrent ones.
func benchPut(b *testing.B, batch bool, par int) {
	ctx := context.Background()
	e := newEnv(b)
	f, closeDB := e.boot(batch)
	defer closeDB()
	b.SetParallelism(par)
	var n int64
	var mu sync.Mutex
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			mu.Lock()
			n++
			k := fmt.Sprintf("%032x", n)
			mu.Unlock()
			if err := f.Put(ctx, k, []byte("x"), "a.pdf", "application/pdf", ""); err != nil {
				b.Error(err)
				return
			}
			if err := f.Claim(ctx, k); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func BenchmarkPutClaimSerial(b *testing.B)          { benchPut(b, false, 1) }
func BenchmarkPutClaimSerialBatch(b *testing.B)     { benchPut(b, true, 1) }
func BenchmarkPutClaimParallel16(b *testing.B)      { benchPut(b, false, 16) }
func BenchmarkPutClaimParallel16Batch(b *testing.B) { benchPut(b, true, 16) }

// Open reads the index (Serve's HEAD and 304 need nothing else).
func BenchmarkIndexRead(b *testing.B) {
	ctx := context.Background()
	e := newEnv(b)
	f, closeDB := e.boot(false)
	defer closeDB()
	for i := 0; i < 500; i++ {
		f.Put(ctx, fmt.Sprintf("%032x", i), []byte("x"), "a.pdf", "application/pdf", "")
	}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i++
			if _, err := f.get(fmt.Sprintf("%032x", i%500)); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

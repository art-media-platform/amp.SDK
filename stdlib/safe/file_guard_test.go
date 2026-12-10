package safe

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"testing"
)

// TestLocalTomeStore_ConcurrentSaveLoad guards the atomic-write contract: a
// reader — a second session opening the same member tome — must never observe a
// torn file.  A non-atomic truncate-then-write lets a concurrent Load unmarshal
// a tome with a nil WrappedDEK; the temp-file + rename publish makes every Load
// observe a complete tome.
func TestLocalTomeStore_ConcurrentSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "member.tome")
	store := NewLocalTomeStore(path)
	ctx := context.Background()

	// Large enough to span multiple write chunks, so a non-atomic write has a
	// wide window for a reader to catch a partial file.
	want := bytes.Repeat([]byte{0xAB}, 64*1024)
	full := &SealedTome{
		Version:    1,
		WrappedDEK: &WrappedDEK{Provider: "fileGuard", Cipherblob: want},
		Cipherblob: want,
	}
	if err := store.Save(ctx, full); err != nil {
		t.Fatalf("seed Save: %v", err)
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}

	const writers, readers, iters = 4, 8, 200
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if err := store.Save(ctx, full); err != nil {
					fail(err)
					return
				}
			}
		}()
	}
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				sealed, err := store.Load(ctx)
				if err != nil {
					fail(err)
					return
				}
				if sealed == nil {
					fail(fmt.Errorf("seeded tome is absent"))
					return
				}
				if sealed.WrappedDEK == nil || !bytes.Equal(sealed.Cipherblob, want) {
					fail(fmt.Errorf("torn read: wrapped DEK present=%t, cipherblob length=%d, want %d",
						sealed.WrappedDEK != nil, len(sealed.Cipherblob), len(want)))
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatal(firstErr)
	}
}

// Close preserves the root for an in-flight wrap and excludes later wraps and unwraps.
func TestFileGuard_CloseDuringWrap(t *testing.T) {
	ctx := t.Context()
	root := []byte("guard root")
	id := []byte("guard id")
	guard := NewFileGuard(root, id).(*fileGuard)
	dek := bytes.Repeat([]byte{1}, DEKSize)
	reader, writer := io.Pipe()
	guard.rand = io.MultiReader(reader, RandReader)

	var wrapped *WrappedDEK
	var wrapErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		wrapped, wrapErr = guard.WrapDEK(ctx, dek, nil)
		reader.Close()
	})
	// Consuming the first salt byte puts the wrap inside its root-use interval.
	if _, err := writer.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	wg.Go(func() { guard.Close() })
	writer.Close()
	wg.Wait()
	if wrapErr != nil {
		t.Fatal(wrapErr)
	}
	peer := NewFileGuard(root, id)
	defer peer.Close()
	got, err := peer.UnwrapDEK(ctx, wrapped, nil)
	if err != nil || !bytes.Equal(got, dek) {
		t.Fatalf("in-flight wrap did not open under its root: %v", err)
	}
	if _, err := guard.WrapDEK(ctx, dek, nil); err == nil {
		t.Error("wrap after Close succeeded")
	}
	if _, err := guard.UnwrapDEK(ctx, wrapped, nil); err == nil {
		t.Error("unwrap after Close succeeded")
	}
}

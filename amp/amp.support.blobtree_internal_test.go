package amp

import (
	"strings"
	"testing"

	"github.com/art-media-platform/amp.SDK/stdlib/safe"
)

// Both Writes refuse a write past BlobLenMax and take one that ends on it.  The stream's byte count is set one byte under the bound
// rather than written.
func TestBlobTree_WriteBound(t *testing.T) {
	hasher, err := NewBlobTreeHasher(safe.HashKitID_SHA2_256)
	if err != nil {
		t.Fatal(err)
	}
	builder, err := NewBlobTreeBuilder(safe.HashKitID_SHA2_256, BlobChunkSizeLog2Min)
	if err != nil {
		t.Fatal(err)
	}
	hasher.total = BlobLenMax - 1
	builder.total = BlobLenMax - 1
	writers := []struct {
		name  string
		write func([]byte) (int, error)
	}{
		{"BlobTreeHasher", hasher.Write},
		{"BlobTreeBuilder", builder.Write},
	}
	for _, writer := range writers {
		if _, err := writer.write(make([]byte, 2)); err == nil || !strings.Contains(err.Error(), "exceeds BlobLenMax") {
			t.Errorf("%s: two bytes past BlobLenMax-1: got %v, want a refusal", writer.name, err)
		}
		if written, err := writer.write(make([]byte, 1)); err != nil || written != 1 {
			t.Errorf("%s: one byte to BlobLenMax: wrote %d, %v", writer.name, written, err)
		}
		if _, err := writer.write(make([]byte, 1)); err == nil {
			t.Errorf("%s: one byte past BlobLenMax accepted", writer.name)
		}
	}
}

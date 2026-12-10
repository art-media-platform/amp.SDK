package tag

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

// drawOf is the 16 entropy bytes newID reads to mint uid.
func drawOf(uid UID) []byte {
	draw := binary.LittleEndian.AppendUint64(nil, uid[0])
	return binary.LittleEndian.AppendUint64(draw, uid[1])
}

// TestNewIDIncompleteDraw checks that exhausting the entropy reader cannot mint a UID.
func TestNewIDIncompleteDraw(t *testing.T) {
	reserved := drawOf(UID{uploadsFamily << familyShift, 0})
	for _, sample := range []struct {
		name string
		draw []byte
		want error
	}{
		{"empty", nil, io.EOF},
		{"reserved then short", append(reserved, 1), io.ErrUnexpectedEOF},
	} {
		t.Run(sample.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != sample.want {
					t.Errorf("panic = %v, want %v", got, sample.want)
				}
			}()
			newID(bytes.NewReader(sample.draw))
		})
	}
}

// TestNewID_NeverReserved: a draw that lands in a reserved family is discarded and the next draw is minted,
// so NewID never returns a reserved UID.
func TestNewID_NeverReserved(t *testing.T) {
	first := UID{uploadsFamily << familyShift, 0}
	last := UID{uploadsFamily<<familyShift | 0xFFFFFFFF, 0xFFFFFFFFFFFFFFFF}
	free := UID{0x0123456789ABCDEF, 0x1122334455667788}
	if !first.IsReserved() || !last.IsReserved() || free.IsReserved() {
		t.Fatalf("IsReserved: first %v, last %v, free %v; want true, true, false", first.IsReserved(), last.IsReserved(), free.IsReserved())
	}

	entropy := bytes.NewReader(bytes.Join([][]byte{drawOf(first), drawOf(last), drawOf(free)}, nil))
	if got := newID(entropy); got != free {
		t.Fatalf("newID minted %#x, want the first draw outside the family %#x", got, free)
	}
	if entropy.Len() != 0 {
		t.Fatalf("%d entropy bytes unread, want all three draws read", entropy.Len())
	}

	for range 1 << 12 {
		if uid := NewID(); uid.IsReserved() {
			t.Fatalf("NewID minted the reserved %#x", uid)
		}
	}
}

package amp

import (
	"encoding/hex"
	"testing"

	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

func TestBlobHolderTagGolden(t *testing.T) {
	planet, blob, vault := tag.UID{1, 2}, tag.UID{3, 4}, tag.UID{5, 6}
	vectors := []struct {
		name   string
		planet tag.UID
		blob   tag.UID
		vault  tag.UID
		want   tag.UID
	}{
		{
			name:   "H1",
			planet: planet,
			blob:   blob,
			vault:  vault,
			want:   tag.UID{0xa30f3e9a08fbaea5, 0x61cc4c76b011c74c},
		},
		{
			name:   "H2",
			planet: planet,
			blob:   blob,
			vault:  tag.UID{5, 7},
			want:   tag.UID{0x289b342a2ad5e41d, 0xc3556ac97cddbb04},
		},
		{
			name:   "H3",
			planet: blob,
			blob:   planet,
			vault:  vault,
			want:   tag.UID{0x7f82ce0be3d537e0, 0xae261f50294f91eb},
		},
	}
	for _, vector := range vectors {
		got, err := BlobHolderTag(vector.planet, vector.blob, vector.vault)
		if err != nil || got != vector.want {
			t.Fatalf("%s: tag %x, want %x (err %v)", vector.name, got.AppendTo(nil), vector.want.AppendTo(nil), err)
		}
		ref := &BlobRef{}
		ref.SetHolderTag(got)
		if ref.HolderTag_0 != vector.want[0] || ref.HolderTag_1 != vector.want[1] || ref.HolderTag() != vector.want {
			t.Fatalf("%s: receipt words %016x %016x", vector.name, ref.HolderTag_0, ref.HolderTag_1)
		}
	}
	digest, err := safe.SigningDigest(safe.HashKitID_SHA2_256, safe.SigningDomain_FounderSet,
		planet.AppendTo(nil), blob.AppendTo(nil), vault.AppendTo(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(digest[:16]); got != "1bf209dce80e3417dbf382fc472feaba" {
		t.Fatalf("H4: founder-domain tag %s", got)
	}
}

package std

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

// uploadsNodeGolden is testdata/uploads-node.json: the family tag and the node vectors of the owner-bound
// uploads address (AOM SD-channel-governance.md §4.1).  Every value in it was computed by Python
// hashlib.blake2s (digest_size=32), never by this package (AOM ZO-design-conventions.md §8.4); its Comment
// states the derivation.  A mirror in another language reads the same file.
type uploadsNodeGolden struct {
	Comment string
	Domain  string
	Family  string
	Vectors []uploadsNodeVector
}

// uploadsNodeVector carries each UID twice, in Base32 and as two big-endian hex words.
type uploadsNodeVector struct {
	Name        string
	Planet      string
	PlanetWords [2]string
	Member      string
	MemberWords [2]string
	PreimageHex string
	DigestHex   string
	Node        string
	NodeWords   [2]string
}

// uploadsNodeMinVectors is the vector count the file was minted with; a truncated file fails every test.
const uploadsNodeMinVectors = 9

func loadUploadsNodeGolden(t *testing.T) uploadsNodeGolden {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "uploads-node.json"))
	if err != nil {
		t.Fatal(err)
	}
	golden := uploadsNodeGolden{}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden.Vectors) < uploadsNodeMinVectors {
		t.Fatalf("%d vectors, want at least %d", len(golden.Vectors), uploadsNodeMinVectors)
	}
	return golden
}

// goldenUID reads one UID of a vector, requiring its Base32 and hex-word forms to agree.
func goldenUID(t *testing.T, label, base32 string, words [2]string) tag.UID {
	t.Helper()
	uid := tag.UID{}
	for i, word := range words {
		value, err := strconv.ParseUint(word, 0, 64)
		if err != nil {
			t.Fatalf("%s: word %d %q: %v", label, i, word, err)
		}
		uid[i] = value
	}
	parsed, err := tag.UID_ParseBase32(base32)
	if err != nil {
		t.Fatalf("%s: Base32 %q: %v", label, base32, err)
	}
	if parsed != uid {
		t.Fatalf("%s: Base32 %q is %#x, its words are %#x", label, base32, parsed, uid)
	}
	if rendered := uid.Base32(); rendered != base32 {
		t.Fatalf("%s: words render %q, the file spells %q", label, rendered, base32)
	}
	return uid
}

func goldenFamily(t *testing.T, golden uploadsNodeGolden) uint32 {
	t.Helper()
	family, err := strconv.ParseUint(golden.Family, 0, 32)
	if err != nil {
		t.Fatalf("Family %q: %v", golden.Family, err)
	}
	return uint32(family)
}

// TestUploadsNode_Golden: UploadsNode reproduces every oracle vector, the preimage is the domain, the planet
// and the member in that order, and the node is the family tag followed by the digest's leftmost 96 bits.
func TestUploadsNode_Golden(t *testing.T) {
	golden := loadUploadsNodeGolden(t)
	family := goldenFamily(t, golden)
	seen := map[tag.UID]string{}
	for _, vector := range golden.Vectors {
		planet := goldenUID(t, vector.Name+": planet", vector.Planet, vector.PlanetWords)
		member := goldenUID(t, vector.Name+": member", vector.Member, vector.MemberWords)
		want := goldenUID(t, vector.Name+": node", vector.Node, vector.NodeWords)

		preimage := append([]byte(golden.Domain), planet.AppendTo(nil)...)
		preimage = member.AppendTo(preimage)
		if got := hex.EncodeToString(preimage); got != vector.PreimageHex {
			t.Fatalf("%s: preimage %s, the file states %s", vector.Name, got, vector.PreimageHex)
		}
		digest, err := hex.DecodeString(vector.DigestHex)
		if err != nil || len(digest) != 32 {
			t.Fatalf("%s: digest %q: %d bytes, %v", vector.Name, vector.DigestHex, len(digest), err)
		}
		leftmost := tag.UID{
			uint64(family)<<32 | uint64(binary.BigEndian.Uint32(digest[0:4])),
			binary.BigEndian.Uint64(digest[4:12]),
		}
		if leftmost != want {
			t.Fatalf("%s: node %#x is not the family and the digest's leftmost 96 bits %#x", vector.Name, want, leftmost)
		}

		if got := UploadsNode(planet, member); got != want {
			t.Fatalf("%s: UploadsNode(%s, %s) = %s, want %s", vector.Name, planet.Base32(), member.Base32(), got.Base32(), want.Base32())
		}
		if prior, dup := seen[want]; dup {
			t.Fatalf("%q and %q share node %s", prior, vector.Name, want.Base32())
		}
		seen[want] = vector.Name
	}
}

// TestUploadsNode_FamilyBand: every derived node lies in the family and is an ordinary set UID; a retired
// uploads/<member> spelling, a time-minted UID and the UIDs beside the family lie outside it.
func TestUploadsNode_FamilyBand(t *testing.T) {
	golden := loadUploadsNodeGolden(t)
	if UploadsFamily>>31 != 1 {
		t.Fatalf("UploadsFamily %#x: the top bit is clear, so a time-minted UID can land in the family", UploadsFamily)
	}
	if UploadsFamily == 0xFFFFFFFF {
		t.Fatalf("UploadsFamily %#x is the sentinel band's prefix", UploadsFamily)
	}

	inFamily := []tag.UID{}
	members := []tag.UID{}
	for _, vector := range golden.Vectors {
		inFamily = append(inFamily, goldenUID(t, vector.Name+": node", vector.Node, vector.NodeWords))
		members = append(members, goldenUID(t, vector.Name+": member", vector.Member, vector.MemberWords))
	}
	for range 64 {
		inFamily = append(inFamily, UploadsNode(tag.NewID(), tag.NewID()))
	}
	for _, node := range inFamily {
		if uint32(node[0]>>32) != UploadsFamily || !IsUploadsNode(node) {
			t.Fatalf("node %#x is outside the family %#x", node, UploadsFamily)
		}
		if !node.IsSet() || node.IsWildcard() {
			t.Fatalf("node %#x is not an ordinary set UID", node)
		}
	}

	first := tag.UID{uint64(UploadsFamily) << 32, 0}
	last := tag.UID{uint64(UploadsFamily)<<32 | 0xFFFFFFFF, 0xFFFFFFFFFFFFFFFF}
	if !IsUploadsNode(first) || !IsUploadsNode(last) {
		t.Fatalf("the family's first and last UIDs %#x, %#x are not both in it", first, last)
	}
	outside := []tag.UID{
		{},
		tag.MaxID(),
		tag.WildcardID(),
		tag.NowID(),
		tag.UID_FromTime(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)),
		{first[0] - 1, 0xFFFFFFFFFFFFFFFF},
		{last[0] + 1, 0},
		{first[0] &^ (1 << 63), 0},
		{uint64(UploadsFamily), 0},
	}
	for _, member := range members {
		outside = append(outside, tag.HashName("uploads/"+member.Base32()).ID)
	}
	for _, uid := range outside {
		if IsUploadsNode(uid) {
			t.Fatalf("%#x reads as an uploads node", uid)
		}
	}
}

// generatedUID matches a UID literal as forge writes it into a consts file.
var generatedUID = regexp.MustCompile(`tag\.UID\{(0x[0-9A-Fa-f]+), (0x[0-9A-Fa-f]+)\}`)

// TestUploadsNode_StdConstsOutsideFamily: no generated constant UID of the SDK lies in the family, where
// only its owner or a founder could write it.
func TestUploadsNode_StdConstsOutsideFamily(t *testing.T) {
	sources := []string{
		"amp.std.consts.go",
		filepath.Join("..", "amp.consts.go"),
		filepath.Join("..", "..", "stdlib", "safe", "safe.consts.go"),
	}
	for _, source := range sources {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		literals := generatedUID.FindAllSubmatch(raw, -1)
		if len(literals) == 0 {
			t.Fatalf("%s: no UID literal found", source)
		}
		for _, literal := range literals {
			uid := tag.UID{}
			for i := range uid {
				value, err := strconv.ParseUint(string(literal[i+1]), 0, 64)
				if err != nil {
					t.Fatalf("%s: %s: %v", source, literal[0], err)
				}
				uid[i] = value
			}
			if IsUploadsNode(uid) {
				t.Errorf("%s: %s lies in the uploads family", source, literal[0])
			}
		}
	}
}

// TestUploadsFamily_ConstMatchesDerivation: the generated UploadsFamily is the oracle's value and is the
// domain's hash, leftmost 32 bits, with the top bit set.
func TestUploadsFamily_ConstMatchesDerivation(t *testing.T) {
	golden := loadUploadsNodeGolden(t)
	if golden.Domain != uploadsNodeDomain {
		t.Fatalf("domain %q, the file states %q", uploadsNodeDomain, golden.Domain)
	}
	if family := goldenFamily(t, golden); family != UploadsFamily {
		t.Fatalf("UploadsFamily %#x, the file states %#x", UploadsFamily, family)
	}
	kit, err := safe.NewHashKit(safe.HashKitID_Blake2s_256)
	if err != nil {
		t.Fatal(err)
	}
	kit.Hasher.Write([]byte(uploadsNodeDomain))
	derived := 0x80000000 | binary.BigEndian.Uint32(kit.Hasher.Sum(nil)[0:4])
	if derived != UploadsFamily {
		t.Fatalf("UploadsFamily %#x, the domain derives %#x", UploadsFamily, derived)
	}
}

// TestUploadsFamily_TagMirrorsStd: stdlib/tag cannot import this package, so UID.IsReserved compares against
// its own copy of UploadsFamily; the copy and the generated constant name one family.
func TestUploadsFamily_TagMirrorsStd(t *testing.T) {
	golden := loadUploadsNodeGolden(t)
	first := tag.UID{uint64(UploadsFamily) << 32, 0}
	last := tag.UID{uint64(UploadsFamily)<<32 | 0xFFFFFFFF, 0xFFFFFFFFFFFFFFFF}
	probes := []tag.UID{
		first,
		last,
		{first[0] - 1, 0xFFFFFFFFFFFFFFFF},
		{last[0] + 1, 0},
		{first[0] &^ (1 << 63), 0},
		{},
		tag.MaxID(),
		tag.NowID(),
	}
	for _, vector := range golden.Vectors {
		probes = append(probes, goldenUID(t, vector.Name+": node", vector.Node, vector.NodeWords))
	}
	for _, uid := range probes {
		if uid.IsReserved() != IsUploadsNode(uid) {
			t.Fatalf("%#x: tag reads reserved=%v, std reads uploads node=%v", uid, uid.IsReserved(), IsUploadsNode(uid))
		}
	}
}

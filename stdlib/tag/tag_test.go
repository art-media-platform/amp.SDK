package tag_test

import (
	"cmp"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

func TestNameAsLabel(t *testing.T) {
	id := tag.UID{0xF777777777777777, 0x123456789abcdef0}

	// empty Text falls back to the UID's compact form
	if got := (tag.Name{ID: id}).AsLabel(); got != id.AsLabel() {
		t.Errorf("empty-Text AsLabel = %q, want UID form %q", got, id.AsLabel())
	}

	// short Text is returned verbatim
	short := tag.Name{}.With("hello.world")
	if got := short.AsLabel(); got != short.Text {
		t.Errorf("short AsLabel = %q, want %q", got, short.Text)
	}

	// long multibyte Text is elided on rune boundaries — never split mid-rune
	long := tag.Name{}.With(strings.Repeat("世", 40)) // 40 runes
	got := long.AsLabel()
	if !utf8.ValidString(got) {
		t.Errorf("AsLabel produced invalid UTF-8: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != 32 { // first 16 + ellipsis + last 15
		t.Errorf("elided rune count = %d, want 32", n)
	}
}

func TestTag(t *testing.T) {
	ampTags := tag.Name{}.With("..amp+.app.")
	if ampTags.Text != "amp.app" {
		t.Fatalf("With() Text failed: got %q", ampTags.Text)
	}
	// Invariant: for an all-lowercase name (Text already canonic), a tag's UID is
	// the atomic hash of its text.
	if ampTags.ID != tag.UID_HashLiteral([]byte(ampTags.Text)) {
		t.Fatalf("ID != HashLiteral(Text): %v", ampTags.ID)
	}
	name := ampTags.With("some-tag+thing")
	if name.Text != "amp.app.some.tag.thing" {
		t.Errorf("With() failed: got %q", name.Text)
	}
	if name.ID != tag.UID_HashLiteral([]byte(name.Text)) {
		t.Fatalf("chained ID != HashLiteral(Text): %v", name.ID)
	}
	base32 := name.ID.Base32()
	if base32 != "5eez7-jtvnt-1d4225-1gsu2-8mqy9" {
		t.Fatalf("tag.UID.Base32() failed: got %v", base32)
	}
	parsed, err := tag.Parse(base32)
	if err != nil || parsed.ID != name.ID {
		t.Fatalf("UID_Parse(Base32) failed: got %v, err=%v", parsed, err)
	}
	if base16 := name.ID.Base16(); base16 != "0xAD6FCF1CEE990B0821142FC68489DBC9" {
		t.Fatalf("tag.UID.Base16() failed: got %v", base16)
	}
	if prefix, suffix := name.LeafTags(2); prefix != "amp.app.some" || suffix != "tag.thing" {
		t.Errorf("LeafTags(2) failed: got prefix=%q, suffix=%q", prefix, suffix)
	}
	{
		Genesis := "בְּרֵאשִׁ֖ית בָּרָ֣א אֱלֹהִ֑ים אֵ֥ת הַשָּׁמַ֖יִם וְאֵ֥ת הָאָֽרֶץ"
		holyExpr := tag.HashName(Genesis)
		if holyExpr.ID.Base32() != "3evfm-jwnbj-2wg7qb-93xk3-zyr2b" {
			t.Fatalf("tag.HashName() failed: got %v", holyExpr.ID.Base32())
		}

		// Reordered literals yield a DISTINCT UID; only a shuffle that reproduces the
		// canonic order keeps it.
		parts := strings.Split(holyExpr.Text, ".")
		for range 3773 {
			rand.Shuffle(len(parts), func(i, j int) {
				parts[i], parts[j] = parts[j], parts[i]
			})
			tryExpr := strings.Join(parts, ".")
			try := tag.HashName(tryExpr)
			if tryExpr == holyExpr.Text {
				if try.ID != holyExpr.ID {
					t.Fatalf("identity permutation changed UID: got %v", try)
				}
			} else if try.ID == holyExpr.ID {
				t.Fatalf("reordered literals collided with canonic UID (commutativity not removed): %q", tryExpr)
			}
		}
	}

	tid := tag.UID{0xF777777777777777, 0x123456789abcdef0}
	if tid.AsLabel() != "ctrrh" {
		t.Errorf("tag.UID.AsLabel() failed: got %q", tid.AsLabel())
	}
	if tid.Base32() != "7rfxv-rfxvr-fxvj4e-2qg2e-ctrrh" {
		t.Errorf("tag.UID.Base32() failed: got %v", tid.Base32())
	}
	if b16 := tid.Base16(); b16 != "0xF777777777777777123456789ABCDEF0" {
		t.Errorf("tag.UID.Base16() failed: got %v", b16)
	}
}

// TestUIDTimeRoundTrip checks nanosecond precision across a Unix second, including both ends.
func TestUIDTimeRoundTrip(t *testing.T) {
	for _, ns := range []int64{0, 1, 500_000_000, 999_999_999} {
		want := time.Unix(42, ns)
		if got := tag.UID_FromTime(want).AsTime(); !got.Equal(want) {
			t.Errorf("AsTime at %d ns: got %v, want %v", ns, got, want)
		}
	}
}

func TestBase32Grouping(t *testing.T) {
	// Geometry golden (5-5-6-5-5), shared verbatim with the C# mirror test so the
	// two formatters cannot drift.
	tid := tag.UID{0xF777777777777777, 0x123456789abcdef0}
	grouped := tid.Base32()
	if grouped != "7rfxv-rfxvr-fxvj4e-2qg2e-ctrrh" {
		t.Fatalf("tag.UID.Base32() failed: got %q", grouped)
	}
	if len(grouped) != tag.UID_Base32GroupedLength {
		t.Fatalf("Base32() length: got %d, want %d", len(grouped), tag.UID_Base32GroupedLength)
	}

	// Lossless: both the grouped and the solid form parse to the same UID
	// (decoders strip '-' and whitespace).
	parsed, err := tag.Parse(grouped)
	if err != nil || parsed.ID != tid {
		t.Fatalf("Parse(grouped) failed: got %v, err=%v", parsed, err)
	}
	solid := strings.ReplaceAll(grouped, "-", "")
	if uid, err := tag.UID_ParseBase32(solid); err != nil || uid != tid {
		t.Fatalf("UID_ParseBase32(solid) failed: got %v, err=%v", uid, err)
	}

	if zero := (tag.UID{}).Base32(); zero != "0" {
		t.Fatalf("zero UID Base32() failed: got %q", zero)
	}
}

// TestUIDLabelSuffix checks the zero spelling and the five-digit suffix, including leading zeroes.
func TestUIDLabelSuffix(t *testing.T) {
	check := func(id tag.UID) {
		t.Helper()
		full := id.Base32()
		want := full[max(0, len(full)-tag.UID_LabelLength):]
		if got := id.AsLabel(); got != want {
			t.Fatalf("AsLabel(%s) = %q, want %q", full, got, want)
		}
	}
	for _, id := range []tag.UID{{}, {1, 0}, {0, 1}, {0, 1<<25 - 1}, {0, 1 << 25}} {
		check(id)
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 64 {
		check(tag.UID{random.Uint64(), random.Uint64()})
	}
}

func TestNameOrderAndIdentity(t *testing.T) {
	// A multi-word name's UID depends on word order.
	if tag.HashName("spaces.plan.tools").ID == tag.HashName("tools.plan.spaces").ID {
		t.Fatal("plain-name UID must depend on word order")
	}
	if tag.HashName("hello world").ID == tag.HashName("world hello").ID {
		t.Fatal("plain-name UID must depend on word order")
	}

	// A single literal hashes atomically — identity unchanged.
	if tag.HashName("hello").ID != tag.UID_HashLiteral([]byte("hello")) {
		t.Fatal("single-literal name must equal HashLiteral(word)")
	}

	// scheme:identifier names keep the name part and the identifier part
	// SEPARATE — hash(name) combined with hash(:identifier).  This must never
	// collapse into one atomic hash of the whole canonic string, or persisted
	// wallet / DID identities orphan.
	for _, expr := range []string{
		"eth:0xabcdef1234567890abcdef1234567890abcdef12",
		"did:key:z6MkExample",
		"did:pkh:eip155:1:0xabcdef1234567890abcdef1234567890abcdef12",
		"https://example.com/path",
	} {
		name := tag.HashName(expr)
		split := tag.PathStart(name.Text)
		if split < 0 {
			t.Fatalf("%q: expected a URL split in canonic %q", expr, name.Text)
		}
		want := tag.UID_HashLiteral([]byte(name.Text[:split])).With(tag.UID_HashLiteral([]byte(name.Text[split:])))
		if name.ID != want {
			t.Fatalf("%q: scheme:identifier UID is not name+identifier combine", expr)
		}
		if name.ID == tag.UID_HashLiteral([]byte(name.Text)) {
			t.Fatalf("%q: scheme:identifier UID collapsed to whole-string hash (regression)", expr)
		}
	}
}

func TestNow(t *testing.T) {
	var prevIDs [64]tag.UID

	prevIDs[0] = tag.UID{100, (^uint64(0)) - 500}

	delta := tag.UID{100, 117}
	for i := 1; i < 64; i++ {
		prevIDs[i] = prevIDs[i-1].Add(delta)
	}
	for i := 1; i < 64; i++ {
		prev := prevIDs[i-1]
		curr := prevIDs[i]
		if prev.CompareTo(curr) >= 0 {
			t.Errorf("Add() returned a non-increasing value: %v >= %v", prev, curr)
		}
		if curr.Subtract(prev) != delta {
			t.Errorf("Subtract() returned a wrong value: got %v, want %v", curr.Subtract(prev), delta)
		}
	}

	epsilon := tag.UID{0, tag.EntropyMask}

	// Fill prevIDs with new NowID values
	for i := range prevIDs {
		prevIDs[i] = tag.NowID()
	}

	// Compare each timestamp with the preceding window, allowing for its entropy bits.
	const sampleCount = 1024

	for i := range sampleCount {
		now := tag.NowID()
		upper := now.Add(epsilon)

		for _, prev := range prevIDs {
			if prev.CompareTo(upper) >= 0 {
				t.Fatalf("NowID outside epsilon: prev=%v upper=%v", prev, upper)
			}
		}

		prevIDs[i&63] = now
	}
}

// TestNowIDDistinct counts distinct UIDs across concurrent callers.
func TestNowIDDistinct(t *testing.T) {
	ids := make([]tag.UID, 1<<20)
	var workers sync.WaitGroup
	for batch := range slices.Chunk(ids, len(ids)/2) {
		workers.Go(func() {
			for i := range batch {
				batch[i] = tag.NowID()
			}
		})
	}
	workers.Wait()

	distinct := make(map[tag.UID]struct{}, len(ids))
	for _, id := range ids {
		distinct[id] = struct{}{}
	}
	if len(distinct) != len(ids) {
		t.Fatalf("got %d distinct NowIDs from %d calls", len(distinct), len(ids))
	}
}

func TestIDOps(t *testing.T) {

	id1 := tag.UID{0x123456789abcdef0, 0x123456789abcdef0}
	id2 := tag.UID{0xC876543210fedcba, 0x9876543210fedcba}

	if id1.CompareTo(id1) != 0 || id1.CompareTo(id2) >= 0 || id2.CompareTo(id1) <= 0 {
		t.Errorf("tag.UID.CompareTo() failed: %v >= %v", id1, id2)
	}

	s1 := id1.Add(id2)
	if s1.Subtract(id1) != id2 || s1.Subtract(id2) != id1 {
		t.Errorf("tag.UID.Add() failed: got %v", id1.Add(id2))
	}
	// Test UID Midpoint
	uid1 := tag.UID{0x5000000000000000, 0x0000000000200100}
	uid2 := tag.UID{0xF000000000000001, 0x0000000000000000}
	mid1 := uid1.Midpoint(uid2)
	mid2 := uid2.Midpoint(uid1)
	expectedMid := tag.UID{0xA000000000000000, 0x8000000000100080}
	if mid1 != expectedMid || mid2 != expectedMid {
		t.Errorf("UID.Midpoint() failed: got %v, want %v", mid1, expectedMid)
	}

	// Test Midpoint when both UIDs are equal
	uidEqual := tag.UID{0xABCDEF1234567890, 0x1234567890ABCDEF}
	midEqual := uidEqual.Midpoint(uidEqual)
	if midEqual != uidEqual {
		t.Errorf("UID.Midpoint() with equal UIDs failed: got %v, want %v", midEqual, uidEqual)
	}

}

// TestAddressOrder checks node, attribute and item precedence across a word boundary, then newest edit first.
func TestAddressOrder(t *testing.T) {
	address := func(node, attr, item, edit tag.UID) tag.Address {
		return tag.Address{
			ElementID: tag.ElementID{
				NodeID: node,
				AttrID: attr,
				ItemID: item,
			},
			EditID: edit,
		}
	}
	low, high := tag.UID{0, ^uint64(0)}, tag.UID{1, 0}
	ordered := []tag.Address{
		address(low, low, low, high),
		address(low, low, low, low),
		address(low, low, high, high),
		address(low, high, low, high),
		address(high, low, low, high),
	}
	for i := range ordered {
		for j := range ordered {
			want := cmp.Compare(i, j)
			if got := ordered[i].Compare(&ordered[j]); got != want {
				t.Fatalf("Compare(%d, %d) = %d, want %d", i, j, got, want)
			}
			if ordered[i].ElementID == ordered[j].ElementID {
				want = 0
			}
			if got := ordered[i].CompareElementID(&ordered[j]); got != want {
				t.Fatalf("CompareElementID(%d, %d) = %d, want %d", i, j, got, want)
			}
		}
	}
}

// BenchmarkNowID guards the mint hot path: NowID must stay crypto-free (the
// per-process entropy is seeded once at init and advanced arithmetically, not
// read from crypto/rand per call).  A regression that added crypto to NowID
// would show up here as a large ns/op jump.
func BenchmarkNowID(b *testing.B) {
	for b.Loop() {
		tag.NowID()
	}
}

// UID_ParseBase32Full admits exactly UID_Base32Length digits: a log line's
// short label — a valid UID_ParseBase32 input — is refused (mutant: the
// digit count unchecked).
func TestUID_ParseBase32Full(t *testing.T) {
	tid := tag.NewID()
	full := tid.Base32()
	if uid, err := tag.UID_ParseBase32Full(full); err != nil || uid != tid {
		t.Fatalf("full UID refused: %v (err %v)", uid, err)
	}
	if uid, err := tag.UID_ParseBase32Full(tid.AsLabel()); err == nil {
		t.Fatalf("short label %q parsed as UID %v", tid.AsLabel(), uid)
	}
	if _, err := tag.UID_ParseBase32Full(full[:len(full)-1]); err == nil {
		t.Fatal("a UID one digit short parsed")
	}
	if uid, err := tag.UID_ParseBase32Full(strings.Repeat("z", 23) + "\xa0"); !errors.Is(err, tag.ErrUnrecognizedFormat) {
		t.Fatalf("23 digits and a separator byte parsed as (%v, %v)", uid, err)
	}
	if _, err := tag.UID_ParseBase32Full(full + "0"); err == nil {
		t.Fatal("a UID one digit long parsed")
	}
	if _, err := tag.UID_ParseBase32Full("not a uid"); err == nil {
		t.Fatal("garbage parsed")
	}
}

func TestUIDBase32Width(test *testing.T) {
	allOnes := tag.UID{^uint64(0), ^uint64(0)}
	for _, sample := range []struct {
		text string
		want tag.UID
		err  error
	}{
		{"7zzzz-zzzzz-zzzzzz-zzzzz-zzzzz", allOnes, nil},
		{"7" + strings.Repeat("Z", 25), allOnes, nil},
		{"8ZZZZ-ZZZZZ-ZZZZZZ-ZZZZZ-ZZZZZ", tag.UID{}, tag.ErrUnrecognizedFormat},
		{"8" + strings.Repeat("z", 25), tag.UID{}, tag.ErrUnrecognizedFormat},
	} {
		test.Run(sample.text, func(test *testing.T) {
			for _, parse := range []func(string) (tag.UID, error){tag.UID_ParseBase32, tag.UID_ParseBase32Full} {
				got, err := parse(sample.text)
				if got != sample.want || !errors.Is(err, sample.err) {
					test.Errorf("got (%v, %v), want (%v, %v)", got, err, sample.want, sample.err)
				}
			}
		})
	}
}

func TestUIDBase32RoundTrip(test *testing.T) {
	for _, want := range []tag.UID{
		{}, {0, 1}, {0, ^uint64(0)}, {1, 0},
		{0x123456789abcdef0, 0xfedcba9876543210}, {^uint64(0), ^uint64(0)},
	} {
		text := want.Base32()
		if got, err := tag.UID_ParseBase32(text); got != want || err != nil {
			test.Errorf("UID_ParseBase32(%q) = (%v, %v), want %v", text, got, err, want)
		}
		if !want.IsNil() {
			if got, err := tag.UID_ParseBase32Full(text); got != want || err != nil {
				test.Errorf("UID_ParseBase32Full(%q) = (%v, %v), want %v", text, got, err, want)
			}
		}
	}
}

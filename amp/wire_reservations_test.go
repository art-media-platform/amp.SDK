package amp_test

// Descriptor pins and encoder regression fixtures for the swarm wire reservations.  The field numbers, enum values,
// reserved numbers and names, and each field's kind, cardinality and presence below are permanent: a renumbering or a
// shape change fails here.  The golden bytes pin this encoder's deterministic output, committed under testdata/ and never
// generated per run; a change there is a wire change or an encoder change.

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/art-media-platform/amp.SDK/amp"
	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// wireFixture is one fully populated message and the name its golden line carries.
type wireFixture struct {
	Name string
	Msg  proto.Message
}

// wirePin is one reserved number: a field of a message, or a value of an enum, by full name.
type wirePin struct {
	Parent string // full name of the message or enum
	Name   string
	Number int32
}

// wireShape pins one field's descriptor shape: kind, cardinality, presence and, for an enum or message field, its type.
type wireShape struct {
	Parent      string // full name of the message
	Name        string
	Kind        protoreflect.Kind
	Cardinality protoreflect.Cardinality
	Presence    bool   // explicit presence: a message field, or a proto3 optional
	Type        string // full name of the enum or message type; "" for a scalar
}

// wireDigest is the digest-to-field vector: 32 distinct bytes, no word a palindrome.
func wireDigest() []byte {
	digest := make([]byte, 32)
	for i := range digest {
		digest[i] = byte(0xA0 + i)
	}
	return digest
}

// digestWord is word k of a digest: the big-endian number of digest bytes 8k … 8k+7.
func digestWord(digest []byte, k int) uint64 {
	return binary.BigEndian.Uint64(digest[8*k : 8*k+8])
}

func reservationFixtures() []wireFixture {
	pieceRange := &amp.BlobPieceRange{
		Begin: 0x0102030405,
		Count: 7,
	}
	haveUpdate := &amp.SyncHaveUpdate{
		PlanetID_0: 0x1111111111111111,
		PlanetID_1: 0x2222222222222222,
		BlobID_0:   0x3333333333333333,
		BlobID_1:   0x4444444444444444,
		Unit:       amp.BlobPieceUnit_Chunk,
		Held:       []*amp.BlobPieceRange{{Begin: 2, Count: 3}, {Begin: 300, Count: 1}},
		Shed:       []*amp.BlobPieceRange{{Begin: 40, Count: 2}},
		Seq:        12,
		RequestID:  0x12345678,
	}
	caps := &amp.LinkCaps{
		Entries: []*amp.LinkCapEntry{
			{Cap: amp.LinkCap_Revision, Value: 1},
			{Cap: amp.LinkCap_MaxFrameBody, Value: 32 << 20},
			{Cap: amp.LinkCap_MaxInboundStreams, Value: 16},
			{Cap: amp.LinkCap_MaxOpenRequests, Value: 64},
			{Cap: amp.LinkCap_HashKit, Value: uint64(safe.HashKitID_Blake2s_256)},
			{Cap: amp.LinkCap_HashKit, Value: uint64(safe.HashKitID_SHA2_256)},
			{Cap: amp.LinkCap_LinkClass, Value: uint64(amp.BlobSourceClass_Radio)},
			{Cap: amp.LinkCap_HavePush, Value: 1},
			{Cap: amp.LinkCap_GrainLevel, Value: 1},
		},
	}
	proof := make([]byte, 2*32) // two sibling digests
	for i := range proof {
		proof[i] = byte(0x40 + i)
	}
	digest := wireDigest()
	entryKit := safe.HashKitID_Blake2s_256 // present 0: stated, not absent
	return []wireFixture{
		{"BlobPieceRange", pieceRange},
		{"SyncHaveUpdate", haveUpdate},
		{"SyncMsg.HaveUpdate", &amp.SyncMsg{HaveUpdate: haveUpdate}},
		{"LinkCapEntry", caps.Entries[1]},
		{"LinkCaps", caps},
		{"BlobFrameExt", &amp.BlobFrameExt{RetryAfterMs: 1500, Proof: proof}},
		{"BlobPullRequest.Have", &amp.BlobPullRequest{
			Kind:       amp.BlobPullKind_Have,
			RequestID:  21,
			Priority:   amp.BlobPullPriority_Interactive,
			HaveMode:   amp.BlobHaveMode_HaveSubscribe,
			LifetimeMs: 30000,
		}},
		{"BlobPullRequest.Grains", &amp.BlobPullRequest{
			Kind:       amp.BlobPullKind_Grains,
			ChunkBegin: 2,
			RequestID:  22,
			GrainBegin: 5,
			GrainCount: 3,
			Priority:   amp.BlobPullPriority_Background,
		}},
		{"BlobRef.reserved", &amp.BlobRef{
			BlobRoot_2:  digestWord(digest, 2),
			BlobRoot_3:  digestWord(digest, 3),
			HolderTag_0: digestWord(digest, 0),
			HolderTag_1: digestWord(digest, 1),
		}},
		{"BlobMeta.reserved", &amp.BlobMeta{Form: amp.BlobMetaForm_GrainTree}},
		{"BlobEntry.reserved", &amp.BlobEntry{
			HashKitID:  &entryKit,
			BlobRoot_2: digestWord(digest, 2),
			BlobRoot_3: digestWord(digest, 3),
		}},
	}
}

func reservationPins() []wirePin {
	return []wirePin{
		{"amp.BlobPullKind", "GrainHashes", 3},
		{"amp.BlobPullKind", "Grains", 4},
		{"amp.BlobPullKind", "GrainHave", 5},
		{"amp.BlobPullRequest", "GrainBegin", 6},
		{"amp.BlobPullRequest", "GrainCount", 7},
		{"amp.BlobPullRequest", "Priority", 8},
		{"amp.BlobPullRequest", "HaveMode", 9},
		{"amp.BlobPullRequest", "LifetimeMs", 10},
		{"amp.BlobPullPriority", "PriorityUnset", 0},
		{"amp.BlobPullPriority", "Interactive", 1},
		{"amp.BlobPullPriority", "Bulk", 2},
		{"amp.BlobPullPriority", "Background", 3},
		{"amp.BlobHaveMode", "HaveOnce", 0},
		{"amp.BlobHaveMode", "HaveSubscribe", 1},
		{"amp.BlobPullReject", "RejectUnset", 0},
		{"amp.BlobPullReject", "Miss", 1},
		{"amp.BlobPullReject", "Throttle", 2},
		{"amp.BlobPullReject", "Busy", 3},
		{"amp.BlobPullReject", "NoMeta", 4},
		{"amp.BlobPullReject", "RejectRevoked", 5},
		{"amp.BlobPullReject", "Renounced", 6},
		{"amp.BlobPullReject", "Unsupported", 7},
		{"amp.BlobPullReject", "BadRequest", 8},
		{"amp.BlobPullReject", "Deferred", 9},
		{"amp.SyncMsg", "HaveUpdate", 7},
		{"amp.SyncHaveUpdate", "PlanetID_0", 1},
		{"amp.SyncHaveUpdate", "PlanetID_1", 2},
		{"amp.SyncHaveUpdate", "BlobID_0", 3},
		{"amp.SyncHaveUpdate", "BlobID_1", 4},
		{"amp.SyncHaveUpdate", "Unit", 5},
		{"amp.SyncHaveUpdate", "Held", 6},
		{"amp.SyncHaveUpdate", "Shed", 7},
		{"amp.SyncHaveUpdate", "Seq", 8},
		{"amp.SyncHaveUpdate", "RequestID", 9},
		{"amp.BlobPieceRange", "Begin", 1},
		{"amp.BlobPieceRange", "Count", 2},
		{"amp.BlobPieceUnit", "PieceUnitUnset", 0},
		{"amp.BlobPieceUnit", "Chunk", 1},
		{"amp.BlobPieceUnit", "Grain", 2},
		{"amp.BlobSourceClass", "SourceClassUnset", 0},
		{"amp.BlobSourceClass", "Local", 1},
		{"amp.BlobSourceClass", "LAN", 2},
		{"amp.BlobSourceClass", "WAN", 3},
		{"amp.BlobSourceClass", "Relay", 4},
		{"amp.BlobSourceClass", "Radio", 5},
		{"amp.BlobMeta", "Form", 4},
		{"amp.BlobMetaForm", "FlatRun", 0},
		{"amp.BlobMetaForm", "GrainTree", 1},
		{"amp.BlobRef", "BlobRoot_2", 25},
		{"amp.BlobRef", "BlobRoot_3", 26},
		{"amp.BlobRef", "HolderTag_0", 27},
		{"amp.BlobRef", "HolderTag_1", 28},
		{"amp.BlobEntry", "HashKitID", 6},
		{"amp.BlobEntry", "BlobRoot_2", 7},
		{"amp.BlobEntry", "BlobRoot_3", 8},
		{"amp.LinkCap", "LinkCapUnset", 0},
		{"amp.LinkCap", "Revision", 1},
		{"amp.LinkCap", "MaxFrameBody", 2},
		{"amp.LinkCap", "MaxInboundStreams", 3},
		{"amp.LinkCap", "MaxOpenRequests", 4},
		{"amp.LinkCap", "HashKit", 5},
		{"amp.LinkCap", "LinkClass", 6},
		{"amp.LinkCap", "HavePush", 7},
		{"amp.LinkCap", "GrainLevel", 8},
		{"amp.LinkCapEntry", "Cap", 1},
		{"amp.LinkCapEntry", "Value", 2},
		{"amp.LinkCaps", "Entries", 1},
		{"amp.BlobFrameExt", "RetryAfterMs", 1},
		{"amp.BlobFrameExt", "Proof", 2},
	}
}

func TestWireReservations_Golden(t *testing.T) {
	checkWireGolden(t, filepath.Join("testdata", "wire-reservations.hex"), reservationFixtures())
}

// reservationUndefinedPins are numbers held by a message's reserved lists with no field defined yet.
func reservationUndefinedPins() []wirePin {
	return []wirePin{
		{"amp.VaultAddr", "VaultID_0", 3},
		{"amp.VaultAddr", "VaultID_1", 4},
		{"amp.BlobRef", "ByteSize", 5},
	}
}

// reservationRetiredNames are names held by a message's or enum's reserved names whose numbers are live or unpaired.
func reservationRetiredNames() []wirePin {
	return []wirePin{
		{Parent: "amp.BlobRef", Name: "TableRoot_0"},
		{Parent: "amp.BlobRef", Name: "TableRoot_1"},
		{Parent: "amp.BlobPullKind", Name: "Table"},
		{Parent: "amp.VaultAddr", Name: "TransportTag"},
	}
}

// reservationShapes pins the descriptor shape of every field the reservations define or describe.
func reservationShapes() []wireShape {
	const (
		scalar   = protoreflect.Optional
		repeated = protoreflect.Repeated
	)
	return []wireShape{
		{"amp.BlobRef", "BlobRoot_2", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobRef", "BlobRoot_3", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobRef", "HolderTag_0", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobRef", "HolderTag_1", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobMeta", "Form", protoreflect.EnumKind, scalar, false, "amp.BlobMetaForm"},
		{"amp.BlobPullRequest", "ChunkBegin", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPullRequest", "ChunkCount", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPullRequest", "RequestID", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPullRequest", "GrainBegin", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPullRequest", "GrainCount", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPullRequest", "Priority", protoreflect.EnumKind, scalar, false, "amp.BlobPullPriority"},
		{"amp.BlobPullRequest", "HaveMode", protoreflect.EnumKind, scalar, false, "amp.BlobHaveMode"},
		{"amp.BlobPullRequest", "LifetimeMs", protoreflect.Int64Kind, scalar, false, ""},
		{"amp.SyncMsg", "HaveUpdate", protoreflect.MessageKind, scalar, true, "amp.SyncHaveUpdate"},
		{"amp.SyncHaveUpdate", "PlanetID_0", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.SyncHaveUpdate", "PlanetID_1", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.SyncHaveUpdate", "BlobID_0", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.SyncHaveUpdate", "BlobID_1", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.SyncHaveUpdate", "Unit", protoreflect.EnumKind, scalar, false, "amp.BlobPieceUnit"},
		{"amp.SyncHaveUpdate", "Held", protoreflect.MessageKind, repeated, false, "amp.BlobPieceRange"},
		{"amp.SyncHaveUpdate", "Shed", protoreflect.MessageKind, repeated, false, "amp.BlobPieceRange"},
		{"amp.SyncHaveUpdate", "Seq", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.SyncHaveUpdate", "RequestID", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPieceRange", "Begin", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobPieceRange", "Count", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.BlobEntry", "BlobID_0", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobEntry", "BlobID_1", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobEntry", "Size", protoreflect.Int64Kind, scalar, false, ""},
		{"amp.BlobEntry", "HashKitID", protoreflect.EnumKind, scalar, true, "safe.HashKitID"},
		{"amp.BlobEntry", "BlobRoot_2", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.BlobEntry", "BlobRoot_3", protoreflect.Fixed64Kind, scalar, false, ""},
		{"amp.LinkCapEntry", "Cap", protoreflect.EnumKind, scalar, false, "amp.LinkCap"},
		{"amp.LinkCapEntry", "Value", protoreflect.Uint64Kind, scalar, false, ""},
		{"amp.LinkCaps", "Entries", protoreflect.MessageKind, repeated, false, "amp.LinkCapEntry"},
		{"amp.BlobFrameExt", "RetryAfterMs", protoreflect.Int64Kind, scalar, false, ""},
		{"amp.BlobFrameExt", "Proof", protoreflect.BytesKind, scalar, false, ""},
	}
}

func TestWireReservations_Numbers(t *testing.T) {
	checkWirePins(t, reservationPins())
	checkWireUndefinedPins(t, reservationUndefinedPins())
	checkWireRetiredNames(t, reservationRetiredNames())
}

func TestWireReservations_Shapes(t *testing.T) {
	checkWireShapes(t, reservationShapes())
}

// Word k of a digest is its bytes 8k … 8k+7 read big-endian; fixed64 then encodes the word little-endian.
func TestWireReservations_DigestWords(t *testing.T) {
	digest := wireDigest()
	want := []uint64{0xA0A1A2A3A4A5A6A7, 0xA8A9AAABACADAEAF, 0xB0B1B2B3B4B5B6B7, 0xB8B9BABBBCBDBEBF}
	for k, word := range want {
		if got := digestWord(digest, k); got != word {
			t.Errorf("word %d is %#x; want %#x", k, got, word)
		}
	}
	wire, err := proto.Marshal(&amp.BlobRef{BlobRoot_2: digestWord(digest, 2)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := hex.EncodeToString(wire), "c901b7b6b5b4b3b2b1b0"; got != want {
		t.Errorf("BlobRoot_2 on the wire is %s; want %s", got, want)
	}
}

// A BlobEntry's HashKitID has explicit presence: absent (not stated) and a stated Blake2s_256 (0) differ on the wire.
func TestWireReservations_BlobEntryKitPresence(t *testing.T) {
	absent, err := proto.Marshal(&amp.BlobEntry{})
	if err != nil {
		t.Fatal(err)
	}
	kit := safe.HashKitID_Blake2s_256
	stated, err := proto.Marshal(&amp.BlobEntry{HashKitID: &kit})
	if err != nil {
		t.Fatal(err)
	}
	if len(absent) != 0 || hex.EncodeToString(stated) != "3000" {
		t.Errorf("absent kit encodes %x, stated Blake2s_256 %x; want empty and 3000", absent, stated)
	}
	decoded := &amp.BlobEntry{}
	if err := proto.Unmarshal(stated, decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.HashKitID == nil || *decoded.HashKitID != safe.HashKitID_Blake2s_256 {
		t.Error("a stated Blake2s_256 kit decodes as absent")
	}
}

// checkWireGolden marshals each fixture deterministically and compares it with its golden line ("Name hex"), an encoder
// regression fixture, then unmarshals the golden bytes back and requires the fixture; the file names exactly the fixtures
// given.
func checkWireGolden(t *testing.T, goldenPath string, fixtures []wireFixture) {
	t.Helper()
	golden := readWireGolden(t, goldenPath)
	if len(golden) != len(fixtures) {
		t.Errorf("%s holds %d lines; %d fixtures", goldenPath, len(golden), len(fixtures))
	}
	for _, fixture := range fixtures {
		wantHex, ok := golden[fixture.Name]
		if !ok {
			t.Errorf("%s: no golden line", fixture.Name)
			continue
		}
		wire, err := proto.MarshalOptions{Deterministic: true}.Marshal(fixture.Msg)
		if err != nil {
			t.Fatalf("%s: marshal: %v", fixture.Name, err)
		}
		if gotHex := hex.EncodeToString(wire); gotHex != wantHex {
			t.Errorf("%s: wire drift\n got:  %s\nwant: %s", fixture.Name, gotHex, wantHex)
		}
		wantWire, err := hex.DecodeString(wantHex)
		if err != nil {
			t.Fatalf("%s: golden hex: %v", fixture.Name, err)
		}
		decoded := fixture.Msg.ProtoReflect().New().Interface()
		if err := proto.Unmarshal(wantWire, decoded); err != nil {
			t.Fatalf("%s: unmarshal golden: %v", fixture.Name, err)
		}
		if !proto.Equal(decoded, fixture.Msg) {
			t.Errorf("%s: golden bytes decode to a different message", fixture.Name)
		}
	}
}

func readWireGolden(t *testing.T, goldenPath string) map[string]string {
	t.Helper()
	file, err := os.Open(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	golden := make(map[string]string)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, hexText, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("%s: malformed line %q", goldenPath, line)
		}
		if _, dup := golden[name]; dup {
			t.Fatalf("%s: duplicate line %q", goldenPath, name)
		}
		golden[name] = strings.TrimSpace(hexText)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return golden
}

// checkWirePins resolves each pin through the registered descriptors and requires its number.
func checkWirePins(t *testing.T, pins []wirePin) {
	t.Helper()
	for _, pin := range pins {
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(pin.Parent))
		if err != nil {
			t.Errorf("%s: %v", pin.Parent, err)
			continue
		}
		got := int32(-1)
		switch parent := desc.(type) {
		case protoreflect.MessageDescriptor:
			if field := parent.Fields().ByName(protoreflect.Name(pin.Name)); field != nil {
				got = int32(field.Number())
			}
		case protoreflect.EnumDescriptor:
			if value := parent.Values().ByName(protoreflect.Name(pin.Name)); value != nil {
				got = int32(value.Number())
			}
		}
		if got != pin.Number {
			t.Errorf("%s.%s is %d; reserved as %d (never reused or renumbered)", pin.Parent, pin.Name, got, pin.Number)
		}
	}
}

// checkWireUndefinedPins requires each pin's message to hold its number and name in its reserved lists, with no field
// defined by either.
func checkWireUndefinedPins(t *testing.T, pins []wirePin) {
	t.Helper()
	for _, pin := range pins {
		desc, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(pin.Parent))
		if err != nil {
			t.Errorf("%s: %v", pin.Parent, err)
			continue
		}
		parent := desc.Descriptor()
		name := protoreflect.Name(pin.Name)
		number := protoreflect.FieldNumber(pin.Number)
		if !parent.ReservedNames().Has(name) || !parent.ReservedRanges().Has(number) {
			t.Errorf("%s: %s %d is not in the reserved lists (never reused or renumbered)", pin.Parent, pin.Name, pin.Number)
		}
		if parent.Fields().ByName(name) != nil || parent.Fields().ByNumber(number) != nil {
			t.Errorf("%s: %s %d is reserved but a field uses it", pin.Parent, pin.Name, pin.Number)
		}
	}
}

// checkWireRetiredNames requires each pin's message or enum to hold its name in its reserved names, with no field or value
// of that name.
func checkWireRetiredNames(t *testing.T, pins []wirePin) {
	t.Helper()
	for _, pin := range pins {
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(pin.Parent))
		if err != nil {
			t.Errorf("%s: %v", pin.Parent, err)
			continue
		}
		name := protoreflect.Name(pin.Name)
		reserved, live := false, true
		switch parent := desc.(type) {
		case protoreflect.MessageDescriptor:
			reserved, live = parent.ReservedNames().Has(name), parent.Fields().ByName(name) != nil
		case protoreflect.EnumDescriptor:
			reserved, live = parent.ReservedNames().Has(name), parent.Values().ByName(name) != nil
		}
		if !reserved || live {
			t.Errorf("%s: %s is not a reserved, unused name (reserved %v, live %v)", pin.Parent, pin.Name, reserved, live)
		}
	}
}

// checkWireShapes resolves each field through the registered descriptors and requires its kind, cardinality, presence
// and type.
func checkWireShapes(t *testing.T, shapes []wireShape) {
	t.Helper()
	for _, shape := range shapes {
		msg, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(shape.Parent))
		if err != nil {
			t.Errorf("%s: %v", shape.Parent, err)
			continue
		}
		field := msg.Descriptor().Fields().ByName(protoreflect.Name(shape.Name))
		if field == nil {
			t.Errorf("%s.%s: no such field", shape.Parent, shape.Name)
			continue
		}
		typeName := ""
		if field.Enum() != nil {
			typeName = string(field.Enum().FullName())
		} else if field.Message() != nil {
			typeName = string(field.Message().FullName())
		}
		got := wireShape{
			Parent:      shape.Parent,
			Name:        shape.Name,
			Kind:        field.Kind(),
			Cardinality: field.Cardinality(),
			Presence:    field.HasPresence(),
			Type:        typeName,
		}
		if got != shape {
			t.Errorf("%s.%s shape is %v %v presence=%v %q; pinned %v %v presence=%v %q", shape.Parent, shape.Name,
				got.Kind, got.Cardinality, got.Presence, got.Type, shape.Kind, shape.Cardinality, shape.Presence, shape.Type)
		}
	}
}

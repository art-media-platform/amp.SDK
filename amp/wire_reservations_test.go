package amp_test

// Golden wire bytes and descriptor pins for the swarm wire reservations: the field numbers and enum values below are
// permanent; a renumbering or a re-encoding fails here.  Goldens are committed under testdata/, never generated per run.

import (
	"bufio"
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
		Unit:       amp.BlobPieceUnit_Grain,
		Held:       []*amp.BlobPieceRange{pieceRange, {Begin: 300, Count: 1}},
		Shed:       []*amp.BlobPieceRange{{Begin: 9, Count: 2}},
		Seq:        12,
	}
	caps := &amp.LinkCaps{
		Entries: []*amp.LinkCapEntry{
			{Cap: amp.LinkCap_Revision, Value: 1},
			{Cap: amp.LinkCap_MaxFrameBody, Value: 32 << 20},
			{Cap: amp.LinkCap_MaxInboundStreams, Value: 16},
			{Cap: amp.LinkCap_MaxOpenRequests, Value: 64},
			{Cap: amp.LinkCap_HashKit, Value: uint64(safe.HashKitID_SHA2_256)},
			{Cap: amp.LinkCap_LinkClass, Value: uint64(amp.BlobSourceClass_Radio)},
			{Cap: amp.LinkCap_HavePush, Value: 1},
			{Cap: amp.LinkCap_GrainLevel, Value: uint64(amp.BlobPullKind_GrainHave)},
		},
	}
	return []wireFixture{
		{"BlobPieceRange", pieceRange},
		{"SyncHaveUpdate", haveUpdate},
		{"SyncMsg.HaveUpdate", &amp.SyncMsg{HaveUpdate: haveUpdate}},
		{"LinkCapEntry", caps.Entries[1]},
		{"LinkCaps", caps},
		{"BlobFrameExt", &amp.BlobFrameExt{RetryAfterMs: 1500, Proof: []byte{0xA0, 0xA1, 0xA2, 0xA3}}},
		{"BlobPullRequest.reserved", &amp.BlobPullRequest{
			Kind:       amp.BlobPullKind_Grains,
			GrainBegin: 5,
			GrainCount: 3,
			Priority:   amp.BlobPullPriority_Background,
			HaveMode:   amp.BlobHaveMode_HaveSubscribe,
			LifetimeMs: 30000,
		}},
		{"BlobRef.reserved", &amp.BlobRef{
			BlobRoot_2:  0x0123456789ABCDEF,
			BlobRoot_3:  0xFEDCBA9876543210,
			HolderTag_0: 0x5555555555555555,
			HolderTag_1: 0x6666666666666666,
		}},
		{"BlobMeta.reserved", &amp.BlobMeta{Form: amp.BlobMetaForm_GrainTree}},
		{"BlobEntry.reserved", &amp.BlobEntry{HashKitID: safe.HashKitID_SHA2_256}},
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
	}
}

func TestWireReservations_Numbers(t *testing.T) {
	checkWirePins(t, reservationPins())
	checkWireUndefinedPins(t, reservationUndefinedPins())
}

// checkWireGolden marshals each fixture deterministically and compares it with its golden line ("Name hex"), then
// unmarshals the golden bytes back and requires the fixture; the file names exactly the fixtures given.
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

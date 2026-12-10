package amp_test

// Golden wire bytes and descriptor pins for the materialization feed's shapes on BlobProgress (SD-planet-storage.md
// §13.6): the field numbers and enum values below are permanent; a renumbering or a re-encoding fails here.

import (
	"path/filepath"
	"testing"

	"github.com/art-media-platform/amp.SDK/amp"
)

func feedFixtures() []wireFixture {
	arrival := &amp.BlobArrival{
		Piece: 0x0102030405,
		Count: 3,
		Slot:  2,
		Unit:  amp.BlobPieceUnit_Chunk,
	}
	source := &amp.BlobSource{
		Slot:            2,
		Class:           amp.BlobSourceClass_LAN,
		State:           amp.BlobSourceState_SourceSetAside,
		RateBytesPerSec: 1250000,
		DeliveredBytes:  0x123456789,
	}
	progress := &amp.BlobProgress{
		Seq:      7,
		Arrivals: []*amp.BlobArrival{{Piece: 0, Count: 1, Slot: 0, Unit: amp.BlobPieceUnit_Chunk}, arrival},
		Sources: []*amp.BlobSource{
			{Slot: 0, Class: amp.BlobSourceClass_Local, State: amp.BlobSourceState_SourceIdle},
			source,
			{Slot: 3, Class: amp.BlobSourceClass_WAN, State: amp.BlobSourceState_SourceGone, DeliveredBytes: 4096},
		},
	}
	shed := &amp.BlobArrival{
		Piece: 40,
		Count: 8,
		Slot:  0,
		AgeMs: 180,
		Unit:  amp.BlobPieceUnit_Chunk,
		State: amp.BlobPieceState_PieceShed,
	}
	delta := &amp.BlobProgress{
		Seq:       8,
		PullState: amp.BlobPullState_NoSource,
		Reason:    amp.BlobPullReason_QueuedAtSource,
		Arrivals:  []*amp.BlobArrival{{Piece: 5, Count: 1, Slot: 2, AgeMs: 40, Unit: amp.BlobPieceUnit_Chunk, State: amp.BlobPieceState_PieceFailed}, shed},
		Sources:   []*amp.BlobSource{source},
		Feed:      amp.BlobFeedMode_FeedDelta,
	}
	return []wireFixture{
		{"BlobArrival", arrival},
		{"BlobSource", source},
		{"BlobProgress.feed", progress},
		{"BlobArrival.state", shed},
		{"BlobProgress.delta", delta},
		{"BlobProgress.snapshot", &amp.BlobProgress{Seq: 9, HaveBits: []byte{0xFF, 0x01}, Feed: amp.BlobFeedMode_FeedSnapshot}},
	}
}

func feedPins() []wirePin {
	return []wirePin{
		{"amp.BlobProgress", "Arrivals", 22},
		{"amp.BlobProgress", "Sources", 23},
		{"amp.BlobArrival", "Piece", 1},
		{"amp.BlobArrival", "Count", 2},
		{"amp.BlobArrival", "Slot", 3},
		{"amp.BlobArrival", "AgeMs", 4},
		{"amp.BlobArrival", "Unit", 5},
		{"amp.BlobArrival", "State", 6},
		{"amp.BlobSource", "Slot", 1},
		{"amp.BlobSource", "Class", 2},
		{"amp.BlobSource", "State", 3},
		{"amp.BlobSource", "RateBytesPerSec", 4},
		{"amp.BlobSource", "DeliveredBytes", 5},
		{"amp.BlobSourceState", "SourceStateUnset", 0},
		{"amp.BlobSourceState", "SourceActive", 1},
		{"amp.BlobSourceState", "SourceIdle", 2},
		{"amp.BlobSourceState", "SourceSetAside", 16},
		{"amp.BlobSourceState", "SourceGone", 24},
		{"amp.BlobProgress", "Feed", 26},
		{"amp.BlobFeedMode", "FeedUnset", 0},
		{"amp.BlobFeedMode", "FeedSnapshot", 1},
		{"amp.BlobFeedMode", "FeedDelta", 2},
		{"amp.BlobPieceState", "PieceHeld", 0},
		{"amp.BlobPieceState", "PieceFailed", 1},
		{"amp.BlobPieceState", "PieceShed", 2},
		{"amp.BlobPullReason", "QueuedAtSource", 19},
	}
}

func TestWireFeed_Golden(t *testing.T) {
	checkWireGolden(t, filepath.Join("testdata", "wire-feed.hex"), feedFixtures())
}

func TestWireFeed_Numbers(t *testing.T) {
	checkWirePins(t, feedPins())
}

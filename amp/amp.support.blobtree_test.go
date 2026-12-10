package amp_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/art-media-platform/amp.SDK/amp"
	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
	"google.golang.org/protobuf/encoding/protowire"
)

// GOLDEN (mint-once): testdata/blobtree/T0..T10 pin the blob tree address.  Every digest there was computed outside the SDK by Python
// hashlib over the tree rules, by recursion, and agreed with the SDK build's own computation digest by digest before it was committed.
// A diff here is a break of every blob address.

const (
	treeGrain  = 1 << amp.BlobGrainSizeLog2
	treeDigest = amp.BlobMetaHashSize
	treeMiB    = 1 << 20
)

// treePattern returns P(length): the byte string whose byte i is i mod 251.  Callers slice one shared buffer; nobody writes to it.
func treePattern(length int) []byte {
	return treePatternBuf()[:length]
}

var treePatternBuf func() []byte = sync.OnceValue(func() []byte {
	pattern := make([]byte, 5*treeMiB+2*treeGrain)
	for i := range pattern {
		pattern[i] = byte(i % 251)
	}
	return pattern
})

type treeVector struct {
	kitID    safe.HashKitID
	input    []byte
	top      []byte
	root     amp.BlobRoot
	fields   map[string]string
	entryExp []uint32 // exponents the vector carries entries for
}

func treeHex(t *testing.T, text string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func loadTreeVector(t *testing.T, name string) *treeVector {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", "blobtree", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	vector := &treeVector{fields: map[string]string{}}
	for _, line := range strings.Split(string(text), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		vector.fields[key] = value
		if exponent, isEntries := strings.CutPrefix(key, "entries."); isEntries {
			parsed, err := strconv.ParseUint(exponent, 10, 32)
			if err != nil {
				t.Fatal(err)
			}
			vector.entryExp = append(vector.entryExp, uint32(parsed))
		}
	}
	kit, err := strconv.Atoi(vector.fields["kit"])
	if err != nil {
		t.Fatal(err)
	}
	vector.kitID = safe.HashKitID(kit)
	if inputHex, isHex := vector.fields["input_hex"]; isHex {
		vector.input = treeHex(t, inputHex)
	} else {
		length := 0
		if _, err := fmt.Sscanf(vector.fields["input"], "P(%d)", &length); err != nil {
			t.Fatalf("%s: input rule %q: %v", name, vector.fields["input"], err)
		}
		vector.input = treePattern(length)
	}
	if vector.fields["total_len"] != strconv.Itoa(len(vector.input)) {
		t.Fatalf("%s: total_len %s, input is %d bytes", name, vector.fields["total_len"], len(vector.input))
	}
	if top, hasTop := vector.fields["top"]; hasTop {
		vector.top = treeHex(t, top)
	}
	vector.root = amp.BlobRoot(treeHex(t, vector.fields["root"]))
	return vector
}

func (vector *treeVector) commit(chunkSizeLog2 uint32) *amp.BlobTreeCommit {
	return &amp.BlobTreeCommit{
		HashKitID:     vector.kitID,
		TotalLen:      int64(len(vector.input)),
		ChunkSizeLog2: chunkSizeLog2,
		Root:          vector.root,
	}
}

func treeHasher(t *testing.T, kitID safe.HashKitID) *amp.BlobTreeHasher {
	t.Helper()
	hasher, err := amp.NewBlobTreeHasher(kitID)
	if err != nil {
		t.Fatal(err)
	}
	return hasher
}

func treeRootOf(t *testing.T, kitID safe.HashKitID, stored []byte) amp.BlobRoot {
	t.Helper()
	hasher := treeHasher(t, kitID)
	hasher.Write(stored)
	return hasher.SumRoot()
}

func treeBuild(t *testing.T, kitID safe.HashKitID, exponent uint32, stored []byte) (*amp.BlobMeta, amp.BlobRoot) {
	t.Helper()
	builder, err := amp.NewBlobTreeBuilder(kitID, exponent)
	if err != nil {
		t.Fatal(err)
	}
	builder.Write(stored)
	return builder.Finish()
}

func treeLeaves(t *testing.T, kitID safe.HashKitID, stored []byte) []byte {
	t.Helper()
	leaves, err := amp.BlobTreeLeaves(kitID, stored)
	if err != nil {
		t.Fatal(err)
	}
	return leaves
}

func treePath(t *testing.T, kitID safe.HashKitID, layer []byte, index uint64) []byte {
	t.Helper()
	path, err := amp.BlobTreePath(kitID, layer, index)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func treeTop(t *testing.T, kitID safe.HashKitID, layer []byte) []byte {
	t.Helper()
	top, err := amp.BlobTreeTop(kitID, layer)
	if err != nil {
		t.Fatal(err)
	}
	return top
}

// treeGrainOf returns grain index of stored: the last grain is the remainder.
func treeGrainOf(stored []byte, index int) []byte {
	return stored[index*treeGrain : min((index+1)*treeGrain, len(stored))]
}

func TestBlobTree_Golden(t *testing.T) {
	roots := map[string]amp.BlobRoot{}
	for _, name := range []string{"T0", "T1", "T2", "T3", "T4", "T5", "T6", "T7", "T8", "T9"} {
		vector := loadTreeVector(t, name)
		roots[name] = vector.root

		hasher := treeHasher(t, vector.kitID)
		hasher.Write(vector.input)
		if top := hasher.SumTop(); !bytes.Equal(top, vector.top) {
			t.Errorf("%s: top drifted from golden:\n got: %x\nwant: %x", name, top, vector.top)
		}
		hasher.Write(vector.input)
		if root := hasher.SumRoot(); root != vector.root {
			t.Errorf("%s: root drifted from golden:\n got: %x\nwant: %x", name, root, vector.root)
		}
		if root, err := amp.BlobTreeRoot(vector.kitID, int64(len(vector.input)), vector.top); err != nil || root != vector.root {
			t.Errorf("%s: BlobTreeRoot(kit, TotalLen, top) = %x, %v", name, root, err)
		}

		for _, exponent := range vector.entryExp {
			want := treeHex(t, vector.fields[fmt.Sprintf("entries.%d", exponent)])
			meta, root := treeBuild(t, vector.kitID, exponent, vector.input)
			if !bytes.Equal(meta.ChunkHashes, want) {
				t.Errorf("%s: entries at %d drifted from golden:\n got: %x\nwant: %x", name, exponent, meta.ChunkHashes, want)
			}
			if root != vector.root {
				t.Errorf("%s: builder root at %d = %x", name, exponent, root)
			}
			if top := treeTop(t, vector.kitID, want); !bytes.Equal(top, vector.top) {
				t.Errorf("%s: golden entries at %d reduce to %x, not top", name, exponent, top)
			}
			if err := vector.commit(exponent).VerifyMeta(meta); err != nil {
				t.Errorf("%s: VerifyMeta at %d: %v", name, exponent, err)
			}
		}
	}

	// T5: a blob of one whole chunk has one entry, and it is top.
	whole := loadTreeVector(t, "T5")
	if whole.fields["entries.20"] != whole.fields["top"] {
		t.Error("T5: the single entry is not top")
	}
	// T8 holds the bytes of T7's flat-form canonical meta: under the tree the two addresses differ.
	if roots["T8"].UID() == roots["T7"].UID() {
		t.Error("T8 and T7 share an address")
	}
	// T9 is T3's bytes under kit 0.
	if roots["T9"] == roots["T3"] {
		t.Error("T9 and T3 share a root across kits")
	}
}

// The ref carries the root as two halves, each a pair of big-endian words.
func TestBlobTree_RootHalves(t *testing.T) {
	root := loadTreeVector(t, "T7").root
	wantUID := tag.UID{binary.BigEndian.Uint64(root[0:8]), binary.BigEndian.Uint64(root[8:16])}
	wantTail := tag.UID{binary.BigEndian.Uint64(root[16:24]), binary.BigEndian.Uint64(root[24:32])}
	if root.UID() != wantUID || root.TailUID() != wantTail {
		t.Errorf("root halves: got %v %v", root.UID(), root.TailUID())
	}
	if !bytes.Equal(root.TailUID().AppendTo(root.UID().AppendTo(nil)), root[:]) || amp.BlobRootFromUIDs(wantUID, wantTail) != root {
		t.Error("root halves do not rebuild the root")
	}
}

// T10: the inclusion path of T7's grain 300, leaf upward.  Its leading digests are the path inside the grain's chunk; the rest is the
// chunk's path within the entries.
func TestBlobTree_GoldenGrainPath(t *testing.T) {
	vector := loadTreeVector(t, "T10")
	blob := loadTreeVector(t, "T7")
	grainIndex, err := strconv.Atoi(vector.fields["grain_index"])
	if err != nil {
		t.Fatal(err)
	}
	inChunkDigests, err := strconv.Atoi(vector.fields["path_in_chunk.20"])
	if err != nil {
		t.Fatal(err)
	}
	goldenPath := treeHex(t, vector.fields["path"])
	grain := treeGrainOf(vector.input, grainIndex)

	leaves := treeLeaves(t, vector.kitID, vector.input)
	if leaf := leaves[grainIndex*treeDigest : (grainIndex+1)*treeDigest]; !bytes.Equal(leaf, treeHex(t, vector.fields["leaf"])) {
		t.Errorf("leaf drifted from golden: %x", leaf)
	}
	if path := treePath(t, vector.kitID, leaves, uint64(grainIndex)); !bytes.Equal(path, goldenPath) {
		t.Errorf("path over the blob's leaves drifted from golden:\n got: %x\nwant: %x", path, goldenPath)
	}

	const grainsPerChunk = treeMiB / treeGrain
	chunkIndex := grainIndex / grainsPerChunk
	chunkLeaves := treeLeaves(t, vector.kitID, vector.input[chunkIndex*treeMiB:(chunkIndex+1)*treeMiB])
	inChunk := treePath(t, vector.kitID, chunkLeaves, uint64(grainIndex%grainsPerChunk))
	above := treePath(t, vector.kitID, treeHex(t, blob.fields["entries.20"]), uint64(chunkIndex))
	if len(inChunk) != inChunkDigests*treeDigest || !bytes.Equal(append(inChunk, above...), goldenPath) {
		t.Errorf("the path within the chunk (%d digests) then within the entries (%d) is not the golden path",
			len(inChunk)/treeDigest, len(above)/treeDigest)
	}

	if err := vector.commit(0).VerifyGrain(uint64(grainIndex), grain, goldenPath); err != nil {
		t.Errorf("VerifyGrain against the root: %v", err)
	}
}

// refTree is the tree by its definition: a recursion over a list of digests, sharing no code with the SDK.  With tagged false it is the
// same construction without the domain bytes.
type refTree struct {
	tagged bool
}

func (ref refTree) hash(tagByte byte, parts ...[]byte) []byte {
	hasher := sha256.New()
	if ref.tagged {
		hasher.Write([]byte{tagByte})
	}
	for _, part := range parts {
		hasher.Write(part)
	}
	return hasher.Sum(nil)
}

func (ref refTree) leaves(stored []byte) [][]byte {
	leaves := [][]byte{}
	for index := 0; index == 0 || index*treeGrain < len(stored); index++ {
		leaves = append(leaves, ref.hash(0x00, treeGrainOf(stored, index)))
	}
	return leaves
}

func (ref refTree) top(digests [][]byte) []byte {
	if len(digests) == 1 {
		return digests[0]
	}
	split := 1
	for split*2 < len(digests) {
		split *= 2
	}
	return ref.hash(0x01, ref.top(digests[:split]), ref.top(digests[split:]))
}

// The streaming hasher's stack of subtree roots is the recursive definition, at every grain count from 1 through a few past 2^7, with
// a full and a short last grain.
func TestBlobTree_HasherMatchesDefinition(t *testing.T) {
	ref := refTree{tagged: true}
	hasher := treeHasher(t, safe.HashKitID_SHA2_256)
	for grains := 1; grains <= 131; grains++ {
		for _, length := range []int{grains * treeGrain, grains*treeGrain - 4095} {
			stored := treePattern(length)
			hasher.Write(stored)
			if top := hasher.SumTop(); !bytes.Equal(top, ref.top(ref.leaves(stored))) {
				t.Fatalf("%d bytes: the hasher's top differs from the definition", length)
			}
		}
	}
}

// The chunk-table property: at every exponent the entries are one level of the same tree, so they reduce to the same top and the root
// does not depend on the exponent.
func TestBlobTree_ChunkTable(t *testing.T) {
	kitID := safe.HashKitID_SHA2_256
	lengths := []int{0, 1, 4095, 4096, 4097, treeMiB - 1, treeMiB, treeMiB + 1, 3 * treeMiB, 4*treeMiB + 1, 5*treeMiB + 4097}
	for _, length := range lengths {
		stored := treePattern(length)
		hasher := treeHasher(t, kitID)
		writers := []io.Writer{hasher}
		builders := []*amp.BlobTreeBuilder{}
		for exponent := uint32(amp.BlobChunkSizeLog2Min); exponent <= amp.BlobChunkSizeLog2Max; exponent++ {
			builder, err := amp.NewBlobTreeBuilder(kitID, exponent)
			if err != nil {
				t.Fatal(err)
			}
			builders = append(builders, builder)
			writers = append(writers, builder)
		}
		if _, err := io.MultiWriter(writers...).Write(stored); err != nil {
			t.Fatal(err)
		}
		top := hasher.SumTop()
		root, err := amp.BlobTreeRoot(kitID, int64(length), top)
		if err != nil {
			t.Fatal(err)
		}
		for _, builder := range builders {
			meta, builtRoot := builder.Finish()
			commit := &amp.BlobTreeCommit{
				HashKitID:     kitID,
				TotalLen:      int64(length),
				ChunkSizeLog2: meta.ChunkSizeLog2,
				Root:          root,
			}
			wantEntries := max(1, (length+(1<<meta.ChunkSizeLog2)-1)>>meta.ChunkSizeLog2)
			if int(meta.NumChunks()) != wantEntries || meta.TotalLen != uint64(length) {
				t.Fatalf("%d bytes at %d: %d entries over %d bytes, want %d",
					length, meta.ChunkSizeLog2, meta.NumChunks(), meta.TotalLen, wantEntries)
			}
			if builtRoot != root || !bytes.Equal(treeTop(t, kitID, meta.ChunkHashes), top) {
				t.Errorf("%d bytes at %d: the entries do not reduce to the blob's top", length, meta.ChunkSizeLog2)
			}
			if err := commit.VerifyMeta(meta); err != nil {
				t.Errorf("%d bytes at %d: VerifyMeta: %v", length, meta.ChunkSizeLog2, err)
			}
			if meta.ChunkSizeLog2 > 22 && length > treeMiB {
				continue // chunk checks at 20–22 cover every multi-entry meta these lengths produce
			}
			for chunkIndex := uint64(0); chunkIndex < meta.NumChunks(); chunkIndex++ {
				offset, chunkLen := meta.ChunkSpan(chunkIndex)
				if err := meta.VerifyTreeChunk(chunkIndex, stored[offset:offset+chunkLen], kitID); err != nil {
					t.Errorf("%d bytes at %d: VerifyTreeChunk %d: %v", length, meta.ChunkSizeLog2, chunkIndex, err)
				}
			}
		}
	}

	// The same property on digests alone reaches entry counts that bytes cannot within budget: a layer of entries at exponent 20,
	// regrouped as the entries of each coarser exponent (runs of 2^(exponent-20), each reduced to its top), keeps its top.
	for _, count := range []int{1, 2, 3, 255, 256, 257, 1023, 1024, 1025, 3000} {
		layer := make([]byte, 0, count*treeDigest)
		for index := range count {
			digest := sha256.Sum256(binary.BigEndian.AppendUint32(nil, uint32(index)))
			layer = append(layer, digest[:]...)
		}
		top := treeTop(t, kitID, layer)
		for shift := 1; shift <= amp.BlobChunkSizeLog2Max-amp.BlobChunkSizeLog2Min; shift++ {
			runLen := treeDigest << shift
			coarse := []byte{}
			for begin := 0; begin < len(layer); begin += runLen {
				coarse = append(coarse, treeTop(t, kitID, layer[begin:min(begin+runLen, len(layer))])...)
			}
			if !bytes.Equal(treeTop(t, kitID, coarse), top) {
				t.Errorf("%d entries regrouped at exponent %d reduce to another top", count, amp.BlobChunkSizeLog2Min+shift)
			}
		}
	}
}

// The root and the entries do not depend on how the stored bytes are cut into writes.
func TestBlobTree_WriteSizes(t *testing.T) {
	kitID := safe.HashKitID_SHA2_256
	stored := treePattern(2*treeMiB + 4097)
	wantMeta, wantRoot := treeBuild(t, kitID, 20, stored)
	if treeRootOf(t, kitID, stored) != wantRoot {
		t.Fatal("the hasher and the builder disagree on one whole write")
	}
	for _, writeSize := range []int{1, 4095, 4097, treeMiB + 1} {
		hasher := treeHasher(t, kitID)
		builder, err := amp.NewBlobTreeBuilder(kitID, 20)
		if err != nil {
			t.Fatal(err)
		}
		for begin := 0; begin < len(stored); begin += writeSize {
			piece := stored[begin:min(begin+writeSize, len(stored))]
			hasher.Write(piece)
			builder.Write(piece)
		}
		meta, root := builder.Finish()
		if hasher.SumRoot() != wantRoot || root != wantRoot || !bytes.Equal(meta.ChunkHashes, wantMeta.ChunkHashes) {
			t.Errorf("writes of %d bytes change the root or the entries", writeSize)
		}
	}
}

// Every grain of a blob proves its place against the root, across grain counts on both sides of the split's powers of two.
func TestBlobTree_GrainPathRoundTrip(t *testing.T) {
	kitID := safe.HashKitID_SHA2_256
	for _, length := range []int{0, 1, 4096, 4097, 3 * treeGrain, 5*treeGrain - 1, 8 * treeGrain, 9 * treeGrain, 257*treeGrain + 17} {
		stored := treePattern(length)
		leaves := treeLeaves(t, kitID, stored)
		commit := &amp.BlobTreeCommit{
			HashKitID: kitID,
			TotalLen:  int64(length),
			Root:      treeRootOf(t, kitID, stored),
		}
		for index := 0; index < len(leaves)/treeDigest; index++ {
			path := treePath(t, kitID, leaves, uint64(index))
			if err := commit.VerifyGrain(uint64(index), treeGrainOf(stored, index), path); err != nil {
				t.Fatalf("%d bytes, grain %d: %v", length, index, err)
			}
		}
	}
}

// A grain's path proves that grain at that index under that commitment, and nothing else.
func TestBlobTree_GrainPathRefusals(t *testing.T) {
	kitID := safe.HashKitID_SHA2_256
	stored := treePattern(2*treeMiB + treeGrain + 100) // 514 grains; the last holds 100 bytes
	const lastIndex = 513
	leaves := treeLeaves(t, kitID, stored)
	commit := amp.BlobTreeCommit{
		HashKitID: kitID,
		TotalLen:  int64(len(stored)),
		Root:      treeRootOf(t, kitID, stored),
	}
	flip := func(data []byte, at int) []byte {
		flipped := bytes.Clone(data)
		flipped[at] ^= 0x01
		return flipped
	}
	path300 := treePath(t, kitID, leaves, 300)
	grain300 := treeGrainOf(stored, 300)
	pathLast := treePath(t, kitID, leaves, lastIndex)
	grainLast := treeGrainOf(stored, lastIndex)
	if err := commit.VerifyGrain(300, grain300, path300); err != nil {
		t.Fatal(err)
	}
	if err := commit.VerifyGrain(lastIndex, grainLast, pathLast); err != nil {
		t.Fatalf("the last short grain: %v", err)
	}

	otherLen, otherKit, otherRoot, shorterBlob, pastMax := commit, commit, commit, commit, commit
	otherLen.TotalLen++ // the same shape, another length under the root
	otherKit.HashKitID = safe.HashKitID_Blake2s_256
	otherRoot.Root[treeDigest-1] ^= 0x01 // a bit of the root's tail, outside the address
	shorterBlob.TotalLen -= 100          // one grain fewer: another shape
	pastMax.TotalLen = amp.BlobLenMax + 1
	paddedLast := append(bytes.Clone(grainLast), make([]byte, treeGrain-len(grainLast))...)

	cases := []struct {
		name   string
		commit amp.BlobTreeCommit
		index  uint64
		grain  []byte
		path   []byte
		want   string // the refusal's reason
	}{
		{"the neighbour index", commit, 301, grain300, path300, "does not reach"},
		{"an index whose path is shorter", commit, 512, grain300, path300, "path is"},
		{"an index past the blob", commit, lastIndex + 1, grain300, path300, "out of range"},
		{"a path one digest short", commit, 300, grain300, path300[:len(path300)-treeDigest], "path is"},
		{"a path one digest long", commit, 300, grain300, append(bytes.Clone(path300), path300[:treeDigest]...), "path is"},
		{"a path cut inside a digest", commit, 300, grain300, path300[:len(path300)-1], "path is"},
		{"a flipped path bit", commit, 300, grain300, flip(path300, 40), "does not reach"},
		{"a flipped grain bit", commit, 300, flip(grain300, 7), path300, "does not reach"},
		{"a grain from another position", commit, 300, treeGrainOf(stored, 301), path300, "does not reach"},
		{"the last grain padded to a full grain", commit, lastIndex, paddedLast, pathLast, "its place holds"},
		{"the last grain one byte short", commit, lastIndex, grainLast[:99], pathLast, "its place holds"},
		{"a full grain at the last index", commit, lastIndex, grain300, pathLast, "its place holds"},
		{"TotalLen one more", otherLen, 300, grain300, path300, "does not reach"},
		{"TotalLen one more, the last grain", otherLen, lastIndex, grainLast, pathLast, "its place holds"},
		{"TotalLen one grain fewer", shorterBlob, 300, grain300, path300, "does not reach"},
		{"TotalLen past BlobLenMax", pastMax, 300, grain300, path300, "BlobLenMax"},
		{"another kit", otherKit, 300, grain300, path300, "does not reach"},
		{"a root that differs in its tail only", otherRoot, 300, grain300, path300, "does not reach"},
	}
	for _, refusal := range cases {
		err := refusal.commit.VerifyGrain(refusal.index, refusal.grain, refusal.path)
		if err == nil || !strings.Contains(err.Error(), refusal.want) {
			t.Errorf("%s: got %v, want a refusal naming %q", refusal.name, err, refusal.want)
		}
	}

}

// A meta that lies about any entry, its length or its shape fails against the 256-bit root; a chunk verifies only at its own index.
func TestBlobTree_MetaAndChunkRefusals(t *testing.T) {
	kitID := safe.HashKitID_SHA2_256
	stored := treePattern(3*treeMiB + 5)
	meta, root := treeBuild(t, kitID, 20, stored)
	coarser, _ := treeBuild(t, kitID, 21, stored)
	hasher := treeHasher(t, kitID)
	hasher.Write(stored)
	top := hasher.SumTop()
	at := func(chunkSizeLog2 uint32) amp.BlobTreeCommit {
		return amp.BlobTreeCommit{
			HashKitID:     kitID,
			TotalLen:      int64(len(stored)),
			ChunkSizeLog2: chunkSizeLog2,
			Root:          root,
		}
	}
	oneEntry := func(chunkSizeLog2 uint32) *amp.BlobMeta {
		return &amp.BlobMeta{
			ChunkSizeLog2: chunkSizeLog2,
			TotalLen:      uint64(len(stored)),
			ChunkHashes:   bytes.Clone(top),
		}
	}
	commit := at(20)
	accepted := []struct {
		commit amp.BlobTreeCommit
		meta   *amp.BlobMeta
	}{
		{commit, meta},
		{at(21), coarser},
		{at(30), oneEntry(30)},
	}
	for _, valid := range accepted {
		if err := valid.commit.VerifyMeta(valid.meta); err != nil {
			t.Fatalf("the blob's own meta at the ref's exponent %d: %v", valid.commit.ChunkSizeLog2, err)
		}
	}

	alter := func(change func(lie *amp.BlobMeta)) *amp.BlobMeta {
		lie := &amp.BlobMeta{
			ChunkSizeLog2: meta.ChunkSizeLog2,
			TotalLen:      meta.TotalLen,
			ChunkHashes:   bytes.Clone(meta.ChunkHashes),
		}
		change(lie)
		return lie
	}
	otherKit, otherRoot, pastMax := commit, commit, commit
	otherKit.HashKitID = safe.HashKitID_Blake2s_256
	otherRoot.Root[treeDigest-1] ^= 0x01
	pastMax.TotalLen = amp.BlobLenMax + 1

	cases := []struct {
		name   string
		commit amp.BlobTreeCommit
		meta   *amp.BlobMeta
		want   string // the refusal's reason
	}{
		{"nil meta", commit, nil, "nil meta"},
		{"a flipped entry bit", commit, alter(func(lie *amp.BlobMeta) { lie.ChunkHashes[70] ^= 0x01 }), "do not reduce"},
		{"two entries exchanged", commit, alter(func(lie *amp.BlobMeta) {
			copy(lie.ChunkHashes[0:treeDigest], meta.ChunkHashes[treeDigest:2*treeDigest])
			copy(lie.ChunkHashes[treeDigest:2*treeDigest], meta.ChunkHashes[0:treeDigest])
		}), "do not reduce"},
		{"one entry short", commit, alter(func(lie *amp.BlobMeta) { lie.ChunkHashes = lie.ChunkHashes[:3*treeDigest] }), "hash bytes"},
		{"one entry long", commit, alter(func(lie *amp.BlobMeta) { lie.ChunkHashes = append(lie.ChunkHashes, top...) }), "hash bytes"},
		{"another TotalLen", commit, alter(func(lie *amp.BlobMeta) { lie.TotalLen++ }), "!= stored length"},
		{"the blob's own meta at 21, the ref's 20", commit, coarser, "!= the ref's"},
		{"exponent 20's entries claimed at 21, the ref's 21", at(21), alter(func(lie *amp.BlobMeta) { lie.ChunkSizeLog2 = 21 }), "hash bytes"},
		{"exponent 21's entries claimed at 20", commit, alter(func(lie *amp.BlobMeta) { lie.ChunkHashes = coarser.ChunkHashes }), "hash bytes"},
		{"one entry (top) at 30, the ref's 20", commit, oneEntry(30), "!= the ref's"},
		{"one entry (top) at 31, the ref's 20", commit, oneEntry(31), "!= the ref's"},
		{"one entry (top) at 31, the ref's 31", at(31), oneEntry(31), "ChunkSizeLog2 31 outside"},
		{"an exponent under the floor, the ref's own", at(19), alter(func(lie *amp.BlobMeta) { lie.ChunkSizeLog2 = 19 }), "ChunkSizeLog2 19 outside"},
		{"a ref with no meta (exponent 0)", at(0), alter(func(lie *amp.BlobMeta) { lie.ChunkSizeLog2 = 0 }), "ChunkSizeLog2 0 outside"},
		{"TotalLen past BlobLenMax", pastMax, alter(func(lie *amp.BlobMeta) { lie.TotalLen = uint64(pastMax.TotalLen) }), "outside [0, BlobLenMax]"},
		{"another kit", otherKit, meta, "do not reduce"},
		{"a root that differs in its tail only", otherRoot, meta, "do not reduce"},
	}
	for _, refusal := range cases {
		err := refusal.commit.VerifyMeta(refusal.meta)
		if err == nil || !strings.Contains(err.Error(), refusal.want) {
			t.Errorf("%s: got %v, want a refusal naming %q", refusal.name, err, refusal.want)
		}
	}

	chunkOne := stored[treeMiB : 2*treeMiB]
	if err := meta.VerifyTreeChunk(1, chunkOne, kitID); err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(chunkOne)
	flipped[treeMiB-1] ^= 0x80
	chunkRefusals := []struct {
		name  string
		index uint64
		chunk []byte
	}{
		{"a flipped byte", 1, flipped},
		{"a chunk at another index", 2, chunkOne},
		{"a chunk one byte short", 1, chunkOne[:treeMiB-1]},
		{"the short last chunk padded", 3, append(bytes.Clone(stored[3*treeMiB:]), 0)},
		{"an index past the meta", 4, chunkOne},
	}
	for _, refusal := range chunkRefusals {
		if err := meta.VerifyTreeChunk(refusal.index, refusal.chunk, kitID); err == nil {
			t.Errorf("%s: VerifyTreeChunk accepted it", refusal.name)
		}
	}
	if err := meta.VerifyTreeChunk(1, chunkOne, safe.HashKitID_Blake2s_256); err == nil {
		t.Error("VerifyTreeChunk accepted a chunk under another kit")
	}

	// A blob that ends on a chunk boundary has no chunk past its last entry: not even an empty one.  The entries carry
	// no spare capacity, as an unmarshaled meta's do not.
	exact, _ := treeBuild(t, kitID, 20, stored[:3*treeMiB])
	exact.ChunkHashes = exact.ChunkHashes[:len(exact.ChunkHashes):len(exact.ChunkHashes)]
	if err := exact.VerifyTreeChunk(3, nil, kitID); err == nil {
		t.Error("VerifyTreeChunk accepted an empty chunk past the last entry")
	}
}

// Malformed inputs are refused, never hashed.
func TestBlobTree_BadInputs(t *testing.T) {
	kitID := safe.HashKitID_SHA2_256
	layer := make([]byte, 3*treeDigest)
	if _, err := amp.BlobTreeTop(kitID, nil); err == nil {
		t.Error("BlobTreeTop accepted an empty layer")
	}
	if _, err := amp.BlobTreeTop(kitID, layer[:treeDigest+1]); err == nil {
		t.Error("BlobTreeTop accepted a layer cut inside a digest")
	}
	if _, err := amp.BlobTreePath(kitID, layer, 3); err == nil {
		t.Error("BlobTreePath accepted an index past the layer")
	}
	if _, err := amp.BlobTreeRoot(kitID, -1, layer[:treeDigest]); err == nil {
		t.Error("BlobTreeRoot accepted a negative length")
	}
	if _, err := amp.BlobTreeRoot(kitID, 0, layer[:treeDigest-1]); err == nil {
		t.Error("BlobTreeRoot accepted a short top")
	}
	for _, exponent := range []uint32{0, amp.BlobChunkSizeLog2Min - 1, amp.BlobChunkSizeLog2Max + 1} {
		if _, err := amp.NewBlobTreeBuilder(kitID, exponent); err == nil {
			t.Errorf("NewBlobTreeBuilder accepted exponent %d", exponent)
		}
	}
	if _, err := amp.NewBlobTreeHasher(safe.HashKitID(9999)); err == nil {
		t.Error("NewBlobTreeHasher accepted an unregistered kit")
	}
}

// RED-VERIFY: why the tree's hashes carry domain bytes.
//
// (1) The cross-form collision.  Derive an address without them — a blob with a meta takes H(its canonical meta), a blob within one
// grain takes H(its bytes) — and the 105-byte blob T8, whose bytes are T7's canonical meta, takes T7's address with no hash work.
// The untagged derivation is built here from SHA2-256 alone.  Under the tree, the golden roots of T7 and T8 differ.
//
// (2) The level overlap.  In the tree itself, without the leaf and node bytes, a 64-byte blob holding a two-grain blob's leaf digests
// has that blob's top: a leaf input is also a node input.  With them the two tops differ.
func TestBlobTree_UntaggedCollides(t *testing.T) {
	big := loadTreeVector(t, "T7")
	small := loadTreeVector(t, "T8")

	// T7's canonical meta in the flat form: entry = H(0x01 ‖ the chunk's run of untagged grain digests), proto3 fields 1–3.
	flatHashes := []byte{}
	for begin := 0; begin < len(big.input); begin += treeMiB {
		run := []byte{0x01}
		for grainBegin := begin; grainBegin < begin+treeMiB; grainBegin += treeGrain {
			digest := sha256.Sum256(big.input[grainBegin : grainBegin+treeGrain])
			run = append(run, digest[:]...)
		}
		entry := sha256.Sum256(run)
		flatHashes = append(flatHashes, entry[:]...)
	}
	canon := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 20)
	canon = protowire.AppendVarint(protowire.AppendTag(canon, 2, protowire.VarintType), uint64(len(big.input)))
	canon = protowire.AppendBytes(protowire.AppendTag(canon, 3, protowire.BytesType), flatHashes)
	if !bytes.Equal(canon, small.input) {
		t.Fatalf("T8's input is not T7's flat-form canonical meta:\n got: %x\nwant: %x", small.input, canon)
	}

	untaggedBig := sha256.Sum256(canon)         // a blob with a meta: H(canonical meta)
	untaggedSmall := sha256.Sum256(small.input) // a blob within one grain: H(bytes)
	if !bytes.Equal(untaggedBig[:16], untaggedSmall[:16]) {
		t.Error("the untagged derivation no longer collides: this test's premise moved")
	}
	if big.root.UID() == small.root.UID() || big.root == small.root {
		t.Error("the tree address of T8 collides with T7's")
	}

	twoGrains := treePattern(2 * treeGrain)
	for _, ref := range []refTree{{tagged: false}, {tagged: true}} {
		leaves := ref.leaves(twoGrains)
		overlap := append(bytes.Clone(leaves[0]), leaves[1]...) // 64 bytes: one grain
		collides := bytes.Equal(ref.top(ref.leaves(overlap)), ref.top(leaves))
		if collides == ref.tagged {
			t.Errorf("tagged=%v: a leaf over two digests equal to their node = %v", ref.tagged, collides)
		}
	}
	taggedTop := refTree{tagged: true}.top(refTree{tagged: true}.leaves(twoGrains))
	hasher := treeHasher(t, safe.HashKitID_SHA2_256)
	hasher.Write(twoGrains)
	if !bytes.Equal(hasher.SumTop(), taggedTop) {
		t.Error("the tagged reference is not the SDK's tree")
	}
}

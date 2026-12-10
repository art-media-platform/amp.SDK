package amp

import (
	"encoding/binary"
	"hash"
	"math/bits"

	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	"github.com/art-media-platform/amp.SDK/stdlib/status"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

// ── The blob tree address ───────────────────────────────────────────────
//
// A blob's address is the root of a binary hash tree over the grains of its STORED bytes (a grain is 2^BlobGrainSizeLog2 bytes; the last
// grain holds the remainder and is never padded):
//
//	leaf(i)    = H(0x00 ‖ grain i)
//	node(L, R) = H(0x01 ‖ L ‖ R)
//	tree(D)    = D[0] over one digest; otherwise node(tree(D[:k]), tree(D[k:])) with k = blobTreeSplit(len(D))
//	top        = tree over all n leaves, n = max(1, ⌈TotalLen / grain⌉): a zero-length blob is one empty grain
//	root       = H(0x02 ‖ u32be(HashKitID) ‖ u64be(TotalLen) ‖ top)
//
// H is the ref's hash kit, every digest its leading BlobMetaHashSize bytes.  The first input byte keeps the three input spaces disjoint,
// and TotalLen fixes the tree's shape and the last grain's length, so the root is a pure function of (kit, bytes).
//
// A meta entry is tree over one chunk's grains.  Every split above a chunk falls on a chunk boundary (the largest power of two below a
// grain count is the chunk's grain count times the largest power of two below the chunk count), so the entries at any exponent are one
// level of the same tree: tree over the entries is top, and the root does not depend on the exponent.

const (
	// The first input byte of each hash names its input space.
	blobTreeLeafTag byte = 0x00
	blobTreeNodeTag byte = 0x01
	blobTreeRootTag byte = 0x02

	// blobTreeRootInputSize is the root's hash input: the tag, the kit, the length, top.
	blobTreeRootInputSize = 1 + 4 + 8 + BlobMetaHashSize

	// blobTreeDepthMax bounds the depth of a tree over any digest count a uint64 holds.
	blobTreeDepthMax = 64
)

// BlobRoot is a blob's 256-bit tree root.  Its leading 16 bytes are the address (BlobTag.UID over the stored bytes, AssetTag.UID over
// the plaintext); the trailing 16 ride the ref beside it, so a verifier compares all 256 bits.
type BlobRoot [BlobMetaHashSize]byte

// UID returns the root's leading 16 bytes: the address.
func (root BlobRoot) UID() tag.UID {
	return tag.UID{binary.BigEndian.Uint64(root[0:8]), binary.BigEndian.Uint64(root[8:16])}
}

// TailUID returns the root's trailing 16 bytes: what the ref carries beside the address.
func (root BlobRoot) TailUID() tag.UID {
	return tag.UID{binary.BigEndian.Uint64(root[16:24]), binary.BigEndian.Uint64(root[24:32])}
}

// BlobRootFromUIDs rebuilds a root from the two halves a ref carries.
func BlobRootFromUIDs(uid, tail tag.UID) BlobRoot {
	root := BlobRoot{}
	binary.BigEndian.PutUint64(root[0:8], uid[0])
	binary.BigEndian.PutUint64(root[8:16], uid[1])
	binary.BigEndian.PutUint64(root[16:24], tail[0])
	binary.BigEndian.PutUint64(root[24:32], tail[1])
	return root
}

// ── Tree arithmetic ─────────────────────────────────────────────────────

// blobTreeSplit is the tree's one split rule (RFC 6962 §2.1): a node over count > 1 digests puts the largest power of two smaller than
// count under its left child.  No leaf is padded or repeated.
func blobTreeSplit(count uint64) uint64 {
	return uint64(1) << (bits.Len64(count-1) - 1)
}

// blobGrainCount is the leaf count of the tree over a span of stored bytes; a zero-length span is one empty grain.
func blobGrainCount(spanLen int64) uint64 {
	return max(1, uint64(spanLen+(1<<BlobGrainSizeLog2)-1)>>BlobGrainSizeLog2)
}

// blobGrainInChunk maps a blob's grain index to the chunk holding it and the grain's index within that chunk.
func blobGrainInChunk(grainIndex uint64, chunkSizeLog2 uint32) (chunkIndex, grainInChunk uint64) {
	grainsLog2 := chunkSizeLog2 - BlobGrainSizeLog2
	return grainIndex >> grainsLog2, grainIndex & (uint64(1)<<grainsLog2 - 1)
}

// blobTreeLayerCount validates a layer (a run of digests: one chunk's leaves, or a blob's entries) and returns its digest count.
func blobTreeLayerCount(layer []byte) (uint64, error) {
	if len(layer) == 0 || len(layer)%BlobMetaHashSize != 0 {
		return 0, status.Code_BadRequest.Errorf("amp: blob tree: %d bytes is not a run of %d-byte digests", len(layer), BlobMetaHashSize)
	}
	return uint64(len(layer) / BlobMetaHashSize), nil
}

// checkBlobTreeLen bounds a declared stored length before it sizes a tree.
func checkBlobTreeLen(totalLen int64) error {
	if totalLen < 0 || totalLen > BlobLenMax {
		return status.Code_BadRequest.Errorf("amp: blob tree: stored length %d outside [0, BlobLenMax]", totalLen)
	}
	return nil
}

// checkBlobChunkSizeLog2 bounds a chunk exponent (AOM SD-planet-storage.md §13.10).
func checkBlobChunkSizeLog2(chunkSizeLog2 uint32) error {
	if chunkSizeLog2 < BlobChunkSizeLog2Min || chunkSizeLog2 > BlobChunkSizeLog2Max {
		return status.Code_BadRequest.Errorf("amp: blob tree: ChunkSizeLog2 %d outside [%d, %d]",
			chunkSizeLog2, BlobChunkSizeLog2Min, BlobChunkSizeLog2Max)
	}
	return nil
}

// blobTreeStep is one level of the walk from a tree's top down to one digest: the sibling subtree left behind.
type blobTreeStep struct {
	begin, end uint64 // the sibling's span of digests
	left       bool   // the sibling is the left child
}

// blobTreeDescend walks the tree over count digests from its top down to digest index, splitting by blobTreeSplit at every node.
// steps[0] is the sibling under the top, steps[depth-1] the sibling beside the digest itself.  The caller ensures index < count.
func blobTreeDescend(index, count uint64) (steps [blobTreeDepthMax]blobTreeStep, depth int) {
	begin, end := uint64(0), count
	for end-begin > 1 {
		mid := begin + blobTreeSplit(end-begin)
		if index < mid {
			steps[depth] = blobTreeStep{
				begin: mid,
				end:   end,
			}
			end = mid
		} else {
			steps[depth] = blobTreeStep{
				begin: begin,
				end:   mid,
				left:  true,
			}
			begin = mid
		}
		depth++
	}
	return steps, depth
}

// ── The hash rules ──────────────────────────────────────────────────────

type blobTreeDigest = [BlobMetaHashSize]byte

// blobTreeKit is one hash state under a kit and the one site of the leaf, node and root rules.
type blobTreeKit struct {
	kitID   safe.HashKitID
	hasher  hash.Hash
	scratch [1 + 2*BlobMetaHashSize]byte // one tagged hash input
	sumBuf  []byte                       // digest scratch, reused (never escapes)
}

func newBlobTreeKit(kitID safe.HashKitID) (*blobTreeKit, error) {
	hashKit, err := newBlobHashKit(kitID)
	if err != nil {
		return nil, err
	}
	kit := &blobTreeKit{
		kitID:  hashKit.HashKitID,
		hasher: hashKit.Hasher,
	}
	return kit, nil
}

// leafBegin opens a leaf; the caller streams the grain's bytes into kit.hasher and closes with sum.
func (kit *blobTreeKit) leafBegin() {
	kit.hasher.Reset()
	kit.scratch[0] = blobTreeLeafTag
	kit.hasher.Write(kit.scratch[:1])
}

// sum closes the hash in progress.
func (kit *blobTreeKit) sum() blobTreeDigest {
	digest := blobTreeDigest{}
	kit.sumBuf = kit.hasher.Sum(kit.sumBuf[:0])
	copy(digest[:], kit.sumBuf)
	return digest
}

func (kit *blobTreeKit) leaf(grain []byte) blobTreeDigest {
	kit.leafBegin()
	kit.hasher.Write(grain)
	return kit.sum()
}

func (kit *blobTreeKit) node(left, right *blobTreeDigest) blobTreeDigest {
	kit.scratch[0] = blobTreeNodeTag
	copy(kit.scratch[1:], left[:])
	copy(kit.scratch[1+BlobMetaHashSize:], right[:])
	kit.hasher.Reset()
	kit.hasher.Write(kit.scratch[:])
	return kit.sum()
}

func (kit *blobTreeKit) root(totalLen int64, top *blobTreeDigest) BlobRoot {
	kit.scratch[0] = blobTreeRootTag
	binary.BigEndian.PutUint32(kit.scratch[1:5], uint32(kit.kitID))
	binary.BigEndian.PutUint64(kit.scratch[5:13], uint64(totalLen))
	copy(kit.scratch[13:], top[:])
	kit.hasher.Reset()
	kit.hasher.Write(kit.scratch[:blobTreeRootInputSize])
	return BlobRoot(kit.sum())
}

// grainTop checks a grain's length for its place in a span of spanLen stored bytes, then climbs its inclusion path to the top of the
// tree over the span's grains.  The path's length is fixed by (grainIndex, spanLen) and checked before any hashing.
func (kit *blobTreeKit) grainTop(spanLen int64, grainIndex uint64, grain, path []byte) (blobTreeDigest, error) {
	count := blobGrainCount(spanLen)
	if grainIndex >= count {
		return blobTreeDigest{}, status.Code_AuthFailed.Errorf("amp: blob tree: grain %d out of range (%d grains)", grainIndex, count)
	}
	wantLen := min(int64(1)<<BlobGrainSizeLog2, spanLen-int64(grainIndex)<<BlobGrainSizeLog2)
	if int64(len(grain)) != wantLen {
		return blobTreeDigest{}, status.Code_AuthFailed.Errorf("amp: blob tree: grain %d is %d bytes, its place holds %d",
			grainIndex, len(grain), wantLen)
	}
	steps, depth := blobTreeDescend(grainIndex, count)
	if len(path) != depth*BlobMetaHashSize {
		return blobTreeDigest{}, status.Code_AuthFailed.Errorf("amp: blob tree: path is %d bytes, grain %d of %d takes %d digests",
			len(path), grainIndex, count, depth)
	}
	digest := kit.leaf(grain)
	for level := depth - 1; level >= 0; level-- {
		sibling := (*blobTreeDigest)(path)
		path = path[BlobMetaHashSize:]
		if steps[level].left {
			digest = kit.node(sibling, &digest)
		} else {
			digest = kit.node(&digest, sibling)
		}
	}
	return digest, nil
}

// blobTreeReducer computes tree over digests pushed one at a time, in O(log count) memory.  It holds the roots of the perfect subtrees
// that blobTreeSplit carves off the count so far, left to right: one per set bit of count.
type blobTreeReducer struct {
	kit   *blobTreeKit
	peaks []blobTreeDigest
	count uint64
}

func newBlobTreeReducer(kitID safe.HashKitID) (*blobTreeReducer, error) {
	kit, err := newBlobTreeKit(kitID)
	if err != nil {
		return nil, err
	}
	return &blobTreeReducer{kit: kit}, nil
}

func (red *blobTreeReducer) reset() {
	red.peaks = red.peaks[:0]
	red.count = 0
}

// push appends one digest.  The split of a perfect subtree is its half, so two equal peaks join as a binary counter carries.
func (red *blobTreeReducer) push(digest *blobTreeDigest) {
	red.peaks = append(red.peaks, *digest)
	red.count++
	for carry := red.count; carry&1 == 0; carry >>= 1 {
		last := len(red.peaks) - 1
		red.peaks[last-1] = red.kit.node(&red.peaks[last-1], &red.peaks[last])
		red.peaks = red.peaks[:last]
	}
}

// sum returns tree over the digests pushed (at least one), leaving the state intact.  The split of a count that is no power of two is
// its highest set bit, so the left child of what remains is always the first peak: the peaks join right to left.
func (red *blobTreeReducer) sum() blobTreeDigest {
	last := len(red.peaks) - 1
	top := red.peaks[last]
	for i := last - 1; i >= 0; i-- {
		top = red.kit.node(&red.peaks[i], &top)
	}
	return top
}

// over returns tree over a validated layer.
func (red *blobTreeReducer) over(layer []byte) blobTreeDigest {
	red.reset()
	for ; len(layer) > 0; layer = layer[BlobMetaHashSize:] {
		red.push((*blobTreeDigest)(layer))
	}
	return red.sum()
}

// ── Streaming ───────────────────────────────────────────────────────────

// BlobTreeHasher computes the tree over a stream of stored bytes in one pass and O(log n) digests of memory.  Stream the bytes through
// Write (any segmentation), then close with SumRoot (the stream is a whole blob) or SumTop (the stream is one chunk).
type BlobTreeHasher struct {
	grain   *blobTreeKit     // the leaf in progress
	reducer *blobTreeReducer // tree over the closed grains
	inGrain int64            // bytes fed into the leaf in progress
	total   int64            // stored bytes seen
}

// NewBlobTreeHasher returns a tree hasher under the given kit (zero = the registry default).
func NewBlobTreeHasher(kitID safe.HashKitID) (*BlobTreeHasher, error) {
	grain, err := newBlobTreeKit(kitID)
	if err != nil {
		return nil, err
	}
	reducer, err := newBlobTreeReducer(kitID)
	if err != nil {
		return nil, err
	}
	hasher := &BlobTreeHasher{
		grain:   grain,
		reducer: reducer,
	}
	return hasher, nil
}

// Write streams stored bytes (io.Writer).
func (hasher *BlobTreeHasher) Write(stored []byte) (int, error) {
	if hasher.total+int64(len(stored)) > BlobLenMax {
		return 0, status.Code_BadRequest.Errorf("amp: BlobTreeHasher: stored length exceeds BlobLenMax (%d)", BlobLenMax)
	}
	written := len(stored)
	grainSize := int64(1) << BlobGrainSizeLog2
	for len(stored) > 0 {
		if hasher.inGrain == 0 {
			hasher.grain.leafBegin()
		}
		span := min(grainSize-hasher.inGrain, int64(len(stored)))
		hasher.grain.hasher.Write(stored[:span])
		hasher.inGrain += span
		hasher.total += span
		stored = stored[span:]
		if hasher.inGrain == grainSize {
			hasher.closeGrain(hasher.grain.sum())
		}
	}
	return written, nil
}

func (hasher *BlobTreeHasher) closeGrain(leaf blobTreeDigest) {
	hasher.reducer.push(&leaf)
	hasher.inGrain = 0
}

// close ends the stream and resets for the next: a partial last grain becomes a leaf, and a zero-length stream is one empty grain.
func (hasher *BlobTreeHasher) close() (top blobTreeDigest, totalLen int64) {
	switch {
	case hasher.inGrain > 0:
		hasher.closeGrain(hasher.grain.sum())
	case hasher.reducer.count == 0:
		hasher.closeGrain(hasher.grain.leaf(nil))
	}
	top = hasher.reducer.sum()
	totalLen = hasher.total
	hasher.Reset()
	return top, totalLen
}

// SumTop closes the stream and returns tree over its grains, resetting for the next stream.  Over one chunk's stored bytes this is the
// chunk's meta entry.
func (hasher *BlobTreeHasher) SumTop() []byte {
	top, _ := hasher.close()
	return top[:]
}

// SumRoot closes the stream as a whole blob and returns its root, resetting for the next stream.
func (hasher *BlobTreeHasher) SumRoot() BlobRoot {
	top, totalLen := hasher.close()
	return hasher.reducer.kit.root(totalLen, &top)
}

// Reset discards any stream in progress.
func (hasher *BlobTreeHasher) Reset() {
	hasher.reducer.reset()
	hasher.inGrain = 0
	hasher.total = 0
}

// BlobTreeBuilder computes a blob's entries at one exponent and its root in a single pass over the stored bytes.  Stream the bytes
// through Write (any segmentation), then Finish.  One-shot; not reusable.
type BlobTreeBuilder struct {
	chunk         *BlobTreeHasher // tree over the chunk in progress
	chunkSizeLog2 uint32
	inChunk       int64  // bytes fed into the chunk in progress
	total         int64  // stored bytes seen
	entries       []byte // closed chunks' entries
}

// NewBlobTreeBuilder returns a builder under the given kit (zero = the registry default) at a chunk exponent within
// [BlobChunkSizeLog2Min, BlobChunkSizeLog2Max].
func NewBlobTreeBuilder(kitID safe.HashKitID, chunkSizeLog2 uint32) (*BlobTreeBuilder, error) {
	if err := checkBlobChunkSizeLog2(chunkSizeLog2); err != nil {
		return nil, err
	}
	chunk, err := NewBlobTreeHasher(kitID)
	if err != nil {
		return nil, err
	}
	builder := &BlobTreeBuilder{
		chunk:         chunk,
		chunkSizeLog2: chunkSizeLog2,
	}
	return builder, nil
}

// Write streams stored bytes (io.Writer).
func (builder *BlobTreeBuilder) Write(stored []byte) (int, error) {
	if builder.total+int64(len(stored)) > BlobLenMax {
		return 0, status.Code_BadRequest.Errorf("amp: BlobTreeBuilder: stored length exceeds BlobLenMax (%d)", BlobLenMax)
	}
	written := len(stored)
	chunkSize := int64(1) << builder.chunkSizeLog2
	for len(stored) > 0 {
		span := min(chunkSize-builder.inChunk, int64(len(stored)))
		builder.chunk.Write(stored[:span])
		builder.inChunk += span
		builder.total += span
		stored = stored[span:]
		if builder.inChunk == chunkSize {
			builder.closeChunk()
		}
	}
	return written, nil
}

func (builder *BlobTreeBuilder) closeChunk() {
	entry, _ := builder.chunk.close()
	builder.entries = append(builder.entries, entry[:]...)
	builder.inChunk = 0
}

// Finish closes the stream and returns the blob's meta (the exponent, the length, the entries) and its root.  A blob within one chunk,
// the zero-length blob included, has one entry, equal to top.
func (builder *BlobTreeBuilder) Finish() (*BlobMeta, BlobRoot) {
	if builder.inChunk > 0 || len(builder.entries) == 0 {
		builder.closeChunk()
	}
	meta := &BlobMeta{
		ChunkSizeLog2: builder.chunkSizeLog2,
		TotalLen:      uint64(builder.total),
		ChunkHashes:   builder.entries,
	}
	reducer := builder.chunk.reducer
	top := reducer.over(meta.ChunkHashes)
	return meta, reducer.kit.root(builder.total, &top)
}

// ── Layers ──────────────────────────────────────────────────────────────

// BlobTreeLeaves returns the leaf layer of a span of stored bytes: one digest per grain, one empty-grain leaf for a zero-length span.
// The span is one chunk, or a whole blob within one chunk.  A long span may be cut at grain boundaries and the layers of its non-empty
// pieces concatenated.
func BlobTreeLeaves(kitID safe.HashKitID, stored []byte) ([]byte, error) {
	kit, err := newBlobTreeKit(kitID)
	if err != nil {
		return nil, err
	}
	grainSize := 1 << BlobGrainSizeLog2
	count := int(blobGrainCount(int64(len(stored))))
	leaves := make([]byte, 0, count*BlobMetaHashSize)
	for i := range count {
		leaf := kit.leaf(stored[i*grainSize : min((i+1)*grainSize, len(stored))])
		leaves = append(leaves, leaf[:]...)
	}
	return leaves, nil
}

// BlobTreeTop reduces a layer to the top of the tree over it: a blob's entries (at any exponent) to top, one chunk's leaves to its entry.
func BlobTreeTop(kitID safe.HashKitID, layer []byte) ([]byte, error) {
	if _, err := blobTreeLayerCount(layer); err != nil {
		return nil, err
	}
	reducer, err := newBlobTreeReducer(kitID)
	if err != nil {
		return nil, err
	}
	top := reducer.over(layer)
	return top[:], nil
}

// BlobTreeRoot returns the root from (kit, TotalLen, top).
func BlobTreeRoot(kitID safe.HashKitID, totalLen int64, top []byte) (BlobRoot, error) {
	if err := checkBlobTreeLen(totalLen); err != nil {
		return BlobRoot{}, err
	}
	if len(top) != BlobMetaHashSize {
		return BlobRoot{}, status.Code_BadRequest.Errorf("amp: BlobTreeRoot: top is %d bytes, not %d", len(top), BlobMetaHashSize)
	}
	kit, err := newBlobTreeKit(kitID)
	if err != nil {
		return BlobRoot{}, err
	}
	return kit.root(totalLen, (*blobTreeDigest)(top)), nil
}

// ── Inclusion paths ─────────────────────────────────────────────────────
//
// A path proves one digest's place in the tree over a layer.  Its encoding is the sibling digests alone, BlobMetaHashSize bytes each,
// ordered from the sibling beside the digest up to the sibling under the top.  No side or level is encoded: the walk by blobTreeSplit
// from the top down to (index, count) fixes each sibling's side and the path's exact length (blobTreeDescend), and a verifier refuses
// any other length before hashing.  Because the entries are one level of the tree, a grain's path within its chunk followed by its
// chunk's path within the entries is the grain's path within the blob.

// BlobTreePath builds the inclusion path of the digest at index within the tree over a layer.
func BlobTreePath(kitID safe.HashKitID, layer []byte, index uint64) ([]byte, error) {
	count, err := blobTreeLayerCount(layer)
	if err != nil {
		return nil, err
	}
	if index >= count {
		return nil, status.Code_BadRequest.Errorf("amp: BlobTreePath: index %d out of range (%d digests)", index, count)
	}
	reducer, err := newBlobTreeReducer(kitID)
	if err != nil {
		return nil, err
	}
	steps, depth := blobTreeDescend(index, count)
	path := make([]byte, 0, depth*BlobMetaHashSize)
	for level := depth - 1; level >= 0; level-- {
		step := steps[level]
		sibling := reducer.over(layer[step.begin*BlobMetaHashSize : step.end*BlobMetaHashSize])
		path = append(path, sibling[:]...)
	}
	return path, nil
}

// ── Verification ────────────────────────────────────────────────────────

// BlobTreeCommit is what a ref commits a blob's stored bytes to: every verifier's input.
type BlobTreeCommit struct {
	HashKitID safe.HashKitID
	TotalLen  int64    // stored length (BlobTag.I)
	Root      BlobRoot // the address and the root's tail
}

// VerifyMeta checks a fetched meta against the commitment: its shape (exponent bounds, TotalLen, the entry count the length fixes),
// then all 256 bits of the root over its entries.  Only a verified meta's entries may be trusted.
func (commit *BlobTreeCommit) VerifyMeta(meta *BlobMeta) error {
	if meta == nil {
		return status.Code_BadRequest.Error("amp: BlobTreeCommit.VerifyMeta: nil meta")
	}
	if err := checkBlobTreeLen(commit.TotalLen); err != nil {
		return err
	}
	if err := checkBlobChunkSizeLog2(meta.ChunkSizeLog2); err != nil {
		return err
	}
	if meta.TotalLen != uint64(commit.TotalLen) {
		return status.Code_AuthFailed.Errorf("amp: BlobTreeCommit.VerifyMeta: TotalLen %d != stored length %d", meta.TotalLen, commit.TotalLen)
	}
	entryCount := max(1, BlobChunkCount(commit.TotalLen, meta.ChunkSizeLog2)) // a blob within one chunk, zero-length included: one entry
	if uint64(len(meta.ChunkHashes)) != entryCount*BlobMetaHashSize {
		return status.Code_AuthFailed.Errorf("amp: BlobTreeCommit.VerifyMeta: %d hash bytes != %d chunks × %d",
			len(meta.ChunkHashes), entryCount, BlobMetaHashSize)
	}
	reducer, err := newBlobTreeReducer(commit.HashKitID)
	if err != nil {
		return err
	}
	top := reducer.over(meta.ChunkHashes)
	if reducer.kit.root(commit.TotalLen, &top) != commit.Root {
		return status.Code_AuthFailed.Error("amp: BlobTreeCommit.VerifyMeta: the entries do not reduce to the committed root")
	}
	return nil
}

// VerifyGrain checks one grain's stored bytes, at grainIndex within the blob, against the commitment through its inclusion path
// within the blob.  It needs no meta.
func (commit *BlobTreeCommit) VerifyGrain(grainIndex uint64, grain, path []byte) error {
	if err := checkBlobTreeLen(commit.TotalLen); err != nil {
		return err
	}
	kit, err := newBlobTreeKit(commit.HashKitID)
	if err != nil {
		return err
	}
	top, err := kit.grainTop(commit.TotalLen, grainIndex, grain, path)
	if err != nil {
		return err
	}
	if kit.root(commit.TotalLen, &top) != commit.Root {
		return status.Code_AuthFailed.Errorf("amp: BlobTreeCommit.VerifyGrain: grain %d does not reach the committed root", grainIndex)
	}
	return nil
}

// VerifyTreeChunk checks one chunk's stored bytes against its entry in a verified meta: the tree over the chunk's grains.
func (meta *BlobMeta) VerifyTreeChunk(chunkIndex uint64, chunk []byte, kitID safe.HashKitID) error {
	if chunkIndex >= meta.NumChunks() {
		return status.Code_AuthFailed.Errorf("amp: VerifyTreeChunk: index %d out of range (%d chunks)", chunkIndex, meta.NumChunks())
	}
	_, wantLen := meta.ChunkSpan(chunkIndex)
	if int64(len(chunk)) != wantLen {
		return status.Code_AuthFailed.Errorf("amp: VerifyTreeChunk: chunk %d is %d bytes, meta says %d", chunkIndex, len(chunk), wantLen)
	}
	hasher, err := NewBlobTreeHasher(kitID)
	if err != nil {
		return err
	}
	hasher.Write(chunk)
	entry, _ := hasher.close()
	if entry != blobTreeDigest(meta.ChunkHash(chunkIndex)) {
		return status.Code_AuthFailed.Errorf("amp: VerifyTreeChunk: chunk %d does not match its meta entry", chunkIndex)
	}
	return nil
}

// VerifyTreeGrain checks one grain's stored bytes, at grainIndex within the blob, against its chunk's entry in a verified meta through
// the grain's inclusion path within that chunk.
func (meta *BlobMeta) VerifyTreeGrain(grainIndex uint64, grain, path []byte, kitID safe.HashKitID) error {
	if err := checkBlobChunkSizeLog2(meta.ChunkSizeLog2); err != nil {
		return err
	}
	chunkIndex, grainInChunk := blobGrainInChunk(grainIndex, meta.ChunkSizeLog2)
	if chunkIndex >= meta.NumChunks() {
		return status.Code_AuthFailed.Errorf("amp: VerifyTreeGrain: grain %d lies past the meta's %d chunks", grainIndex, meta.NumChunks())
	}
	kit, err := newBlobTreeKit(kitID)
	if err != nil {
		return err
	}
	_, chunkLen := meta.ChunkSpan(chunkIndex)
	entry, err := kit.grainTop(chunkLen, grainInChunk, grain, path)
	if err != nil {
		return err
	}
	if entry != blobTreeDigest(meta.ChunkHash(chunkIndex)) {
		return status.Code_AuthFailed.Errorf("amp: VerifyTreeGrain: grain %d does not reach its chunk's entry", grainIndex)
	}
	return nil
}

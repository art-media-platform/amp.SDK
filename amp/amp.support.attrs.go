package amp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	"github.com/art-media-platform/amp.SDK/stdlib/status"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
	"google.golang.org/protobuf/proto"
)

const (
	// DefaultMaxGracePeriod is the default epoch grace period in seconds (90 days).
	// After an epoch rotation, old-epoch TxMsgs are accepted for this duration.
	DefaultMaxGracePeriod int64 = 90 * 24 * 60 * 60

	// DefaultQuarantineRetention is the default TTL for quarantined journal
	// entries — a failed MemberProof or signature, an authority refusal (7 days).
	// Long enough for the refusal, and a Strike citing it where one names an
	// authenticated author, to be audited against the rejected bytes.
	// One of TWO quarantine TTL doors: the O4 §4.24 restore-ceremony CLI carries
	// its own default (720h) — the doors are independent and may diverge.
	DefaultQuarantineRetention int64 = 7 * 24 * 60 * 60

	// DefaultMaxFutureSkew is the default intake guard for future-stamped TxMsgs
	// (5 minutes, in seconds).  NTP-configured devices are sub-second; 5 minutes
	// covers mild clock drift and devices briefly offline.  Further-future stamps
	// are dropped at intake — cheaper than quarantine and prevents journal spam.
	DefaultMaxFutureSkew int64 = 5 * 60

	// DefaultMaxTxMsgSize caps a single TxMsg's wire size (1 MB).
	DefaultMaxTxMsgSize int64 = 1 * 1024 * 1024

	// DefaultMaxBytesPerWindow is the default per-member byte budget (100 MB)
	// within the sliding rate-limit window.
	DefaultMaxBytesPerWindow int64 = 100 * 1024 * 1024

	// DefaultMaxTxPerWindow is the default per-member TxMsg count budget (10000)
	// within the sliding rate-limit window.
	DefaultMaxTxPerWindow int64 = 10000

	// DefaultRateLimitWindow is the default sliding window duration in seconds (24h).
	DefaultRateLimitWindow int64 = 24 * 60 * 60

	// DefaultMaxPendingPerEpoch caps late-key pending entries tracked per epoch UID.
	DefaultMaxPendingPerEpoch uint32 = 1000

	// DefaultMaxPendingEpochs caps the number of distinct epochs with pending entries.
	DefaultMaxPendingEpochs uint32 = 100

	// DefaultBootstrapTTL is the default invite-token validity window in seconds (7 days).
	// PlanetInvite tokens expire after this duration unless the issuing planet's
	// VaultConfig.BootstrapTTLSecs sets a per-planet override.  A leaked token is
	// useless past expiry; bounds the exposure window of out-of-band invite delivery.
	DefaultBootstrapTTL int64 = 7 * 24 * 60 * 60

	// DefaultMaxBlobBytesPerWindow is the default per-peer blob byte budget (1 TiB)
	// within the blob sliding window.  Sized for large-media sync — generous so
	// legitimate transfers pass; a hostile-environment operator tightens it per-planet
	// via VaultConfig.MaxBlobBytesPerWindow.
	DefaultMaxBlobBytesPerWindow int64 = 1 << 40

	// DefaultMaxBlobBytesPerObject caps a SINGLE blob's stored byte size (1 TiB) — the per-object
	// ceiling distinct from the per-window budget.  Bounds the otherwise 1 PiB-declarable transfer
	// the sliding-window budget alone admits; a hostile-environment operator tightens it per-planet
	// via VaultConfig.MaxBlobBytesPerObject.
	DefaultMaxBlobBytesPerObject int64 = 1 << 40

	// DefaultBlobRateLimitWindow is the default blob byte-budget window in seconds (24h).
	DefaultBlobRateLimitWindow int64 = 24 * 60 * 60

	// DefaultMemberAdmission is the admission posture an epoch with an unset
	// Admission field resolves to: invite-only — admission is invite-first and
	// open registration is opt-in per epoch (O4 §4.9, AOM SD-security-sync.md §8.5).
	DefaultMemberAdmission MemberAdmission = MemberAdmission_AdmissionInviteOnly
)

// PlaintextUID is the asset (plaintext) identity: the leading 16 bytes of the plaintext hash.
// Stable across epochs — the member-side identity used for caching and arrangement.
func (ref *BlobRef) PlaintextUID() tag.UID {
	if ref.AssetTag != nil {
		return ref.AssetTag.UID()
	}
	return tag.UID{ref.Hash_0, ref.Hash_1}
}

// StorageUID is the stored-bytes identity: the leading 16 bytes of hash(stored bytes) — ciphertext
// for a sealed blob, == PlaintextUID for a planet-public one.  The relay / on-disk routing key.
func (ref *BlobRef) StorageUID() tag.UID {
	if ref.BlobTag != nil {
		return ref.BlobTag.UID()
	}
	return ref.PlaintextUID()
}

// BlobHolderTag identifies a candidate vault on a receipt for this planet and stored blob (SD-planet-storage §13.9).
func BlobHolderTag(planetID, blobID, vaultID tag.UID) (tag.UID, error) {
	digest, err := safe.SigningDigest(safe.HashKitID_SHA2_256, safe.SigningDomain_HolderTag,
		planetID.AppendTo(nil), blobID.AppendTo(nil), vaultID.AppendTo(nil))
	if err != nil {
		return tag.UID{}, err
	}
	return tag.UID{binary.BigEndian.Uint64(digest[:8]), binary.BigEndian.Uint64(digest[8:16])}, nil
}

// HolderTag returns the receipt's per-blob vault tag (SD-planet-storage §13.9).
func (ref *BlobRef) HolderTag() tag.UID {
	return tag.UID{ref.GetHolderTag_0(), ref.GetHolderTag_1()}
}

// SetHolderTag sets the receipt's per-blob vault tag (SD-planet-storage §13.9).
func (ref *BlobRef) SetHolderTag(holderTag tag.UID) {
	ref.HolderTag_0, ref.HolderTag_1 = holderTag[0], holderTag[1]
}

// IsPublic reports whether the blob is planet-public (unsealed): the stored bytes are the plaintext,
// so StorageUID == PlaintextUID and no epoch key is needed to read it.
func (ref *BlobRef) IsPublic() bool {
	return ref.EpochID_0 == 0 && ref.EpochID_1 == 0
}

// GracePeriod returns the effective grace period for this epoch's terms.
// Returns DefaultMaxGracePeriod if MaxGracePeriod is zero (unset).
func (terms *EpochTerms) GracePeriod() int64 {
	if terms == nil || terms.MaxGracePeriod <= 0 {
		return DefaultMaxGracePeriod
	}
	return terms.MaxGracePeriod
}

// Helpers on *VaultConfig convert the on-wire units into runtime-friendly forms
// (e.g. seconds → time.Duration) and substitute DefaultXxx when the proto field
// is unset.  Helpers that would collide with generated proto field names (plain
// count/byte fields) are NOT defined — callers read those via the proto-generated
// GetXxx getters combined with nonZeroInt64/nonZeroUint32 below.

// QuarantineRetention returns the effective journal quarantine TTL as a time.Duration.
// Nil-safe: returns DefaultQuarantineRetention seconds when config is nil or the field is zero.
func (config *VaultConfig) QuarantineRetention() time.Duration {
	secs := int64(0)
	if config != nil {
		secs = config.QuarantineRetentionSecs
	}
	if secs <= 0 {
		secs = DefaultQuarantineRetention
	}
	return time.Duration(secs) * time.Second
}

// MaxFutureSkew returns the effective future-stamp intake guard as a time.Duration.
// Nil-safe: returns DefaultMaxFutureSkew seconds when config is nil or the field is zero.
func (config *VaultConfig) MaxFutureSkew() time.Duration {
	secs := int64(0)
	if config != nil {
		secs = config.MaxFutureSkewSecs
	}
	if secs <= 0 {
		secs = DefaultMaxFutureSkew
	}
	return time.Duration(secs) * time.Second
}

// RateLimitWindow returns the effective sliding rate-limit window as a time.Duration.
// Nil-safe: returns DefaultRateLimitWindow seconds when config is nil or the field is zero.
func (config *VaultConfig) RateLimitWindow() time.Duration {
	secs := int64(0)
	if config != nil {
		secs = config.RateLimitWindowSecs
	}
	if secs <= 0 {
		secs = DefaultRateLimitWindow
	}
	return time.Duration(secs) * time.Second
}

// BootstrapTTL returns the effective invite-token validity window as a time.Duration.
// Nil-safe: returns DefaultBootstrapTTL seconds when config is nil or the field is zero.
func (config *VaultConfig) BootstrapTTL() time.Duration {
	secs := int64(0)
	if config != nil {
		secs = config.BootstrapTTLSecs
	}
	if secs <= 0 {
		secs = DefaultBootstrapTTL
	}
	return time.Duration(secs) * time.Second
}

// BlobRateLimitWindow returns the effective blob byte-budget window as a time.Duration.
// Nil-safe: falls back to the TxMsg RateLimitWindowSecs, then DefaultBlobRateLimitWindow,
// when config is nil or both fields are zero.
func (config *VaultConfig) BlobRateLimitWindow() time.Duration {
	secs := int64(0)
	if config != nil {
		secs = config.BlobRateLimitWindowSecs
		if secs <= 0 {
			secs = config.RateLimitWindowSecs
		}
	}
	if secs <= 0 {
		secs = DefaultBlobRateLimitWindow
	}
	return time.Duration(secs) * time.Second
}

// IsExpired reports whether the invite token has passed its bootstrap TTL
// relative to now.  ExpiresAt of 0 means "no expiry" (issuer opted out) and
// always returns false.  Nil-safe: a nil invite is treated as expired.
func (invite *PlanetInvite) IsExpired(now time.Time) bool {
	if invite == nil {
		return true
	}
	if invite.ExpiresAt <= 0 {
		return false
	}
	return now.Unix() > invite.ExpiresAt
}

// NonZeroInt64 returns val when non-zero, else fallback — typed default-resolver
// for optional proto int64 fields where zero means "use the protocol default."
func NonZeroInt64(val, fallback int64) int64 {
	if val > 0 {
		return val
	}
	return fallback
}

// NonZeroUint32 is the uint32 counterpart to NonZeroInt64.
func NonZeroUint32(val, fallback uint32) uint32 {
	if val > 0 {
		return val
	}
	return fallback
}

// TxWithinGracePeriod returns true if a TxMsg authored under a previous epoch
// is still within the acceptance window relative to this (newer) epoch.
// txTimeID is the TxMsg's TxID; newEpochTimeID is this epoch's creation timestamp.
//
// Direction: tx is OLDER than the epoch — used to bound how much lag is
// tolerated from a member operating on stale state.  See WithinRevocationCliff
// for the symmetric direction (tx newer than a cut event).
func (terms *EpochTerms) TxWithinGracePeriod(txTimeID, newEpochTimeID tag.UID) bool {
	txUnix := txTimeID.Unix()
	epochUnix := newEpochTimeID.Unix()
	if txUnix >= epochUnix {
		return true // TxMsg is newer than or concurrent with the epoch — always accept
	}
	return (epochUnix - txUnix) <= terms.GracePeriod()
}

// WithinRevocationCliff returns true if a TxMsg authored at txTimeID is
// still acceptable from a member who was revoked or suspended under the
// MemberEpoch posted at cutTimeID.
//
// Accepts unconditionally if the tx predates the cut (legitimate in-flight
// authoring under still-valid authority).  After the cut, accepts only
// within MaxGracePeriod — past that threshold the revoked member's
// signatures lose authority and TxMsgs are rejected.
//
// Direction: tx is NEWER than (or concurrent with) the cut event.  This is
// the revocation cliff per AOM SD-security-sync.md §5.3.1.
func (terms *EpochTerms) WithinRevocationCliff(txTimeID, cutTimeID tag.UID) bool {
	txUnix := txTimeID.Unix()
	cutUnix := cutTimeID.Unix()
	if txUnix <= cutUnix {
		return true // tx authored at or before the cut — legitimate pre-cut authority
	}
	return (txUnix - cutUnix) <= terms.GracePeriod()
}

func TagFromName(name tag.Name) *Tag {
	return &Tag{
		UID_0: name.ID[0],
		UID_1: name.ID[1],
		Text:  name.Text,
	}
}

func TagFromUID(id tag.UID) *Tag {
	return &Tag{
		UID_0: id[0],
		UID_1: id[1],
	}
}

// EffectiveCryptoKit returns the CryptoKitID in force for this epoch's terms,
// defaulting to Poly25519 if the terms are nil or the kit is unspecified.
func (terms *EpochTerms) EffectiveCryptoKit() safe.CryptoKitID {
	if terms == nil {
		return safe.Crypto.Poly25519.ID
	}
	if kit := terms.CryptoKitID(); !kit.IsNil() {
		return kit
	}
	return safe.Crypto.Poly25519.ID
}

// CryptoKitID returns the crypto-suite UID declared by this epoch's terms; the
// nil UID resolves to the default via EffectiveCryptoKit.
func (terms *EpochTerms) CryptoKitID() safe.CryptoKitID {
	return tag.UID{terms.CryptoKitID_0, terms.CryptoKitID_1}
}

// SetCryptoKitID sets the epoch's crypto-suite UID.
func (terms *EpochTerms) SetCryptoKitID(uid safe.CryptoKitID) {
	terms.CryptoKitID_0, terms.CryptoKitID_1 = uid[0], uid[1]
}

// SigningCryptoKitID returns the client's declared signing-suite UID.
func (req *Login) SigningCryptoKitID() safe.CryptoKitID {
	if req.SigningKey == nil {
		return safe.CryptoKitID{}
	}
	return req.SigningKey.Kit()
}

// SigningPubKey returns the client's declared signing public key bytes.
func (req *Login) SigningPubKey() []byte {
	if req.SigningKey == nil {
		return nil
	}
	return req.SigningKey.PubKey
}

// SetSigningKey sets the client's signing identity (pubkey + suite).
func (req *Login) SetSigningKey(kitID safe.CryptoKitID, pubKey []byte) {
	req.SigningKey = &safe.KeyRef{
		Kit_0:  kitID[0],
		Kit_1:  kitID[1],
		Type:   safe.KeyType_SigningKey,
		PubKey: pubKey,
	}
}

// EffectiveHashKit returns the HashKitID in force for this epoch — the per-epoch
// content/digest hash policy.  An absent field resolves to the default content
// hash kit (the zero value), so nil terms resolve there too.  HashKit is the authoritative home: the hash axis is
// orthogonal to the crypto suite (content addressing applies to blobs that carry
// no suite), so it is selected and carried independently, and it may rotate from
// epoch to epoch just like CryptoKitID.
func (terms *EpochTerms) EffectiveHashKit() safe.HashKitID {
	if terms == nil {
		return safe.HashKitID_Blake2s_256
	}
	return terms.HashKit
}

// EffectiveAdmission returns the member-admission posture in force for this
// epoch's terms, resolving nil terms or an unset field to
// DefaultMemberAdmission (invite-only).
func (terms *EpochTerms) EffectiveAdmission() MemberAdmission {
	if terms == nil || terms.Admission == MemberAdmission_AdmissionUnset {
		return DefaultMemberAdmission
	}
	return terms.Admission
}

// Ceiling returns the highest GrantedAccess a root Admin's invite may carry
// and still be admitted unattended under this posture; false when no root
// Admin's invite is: DelegatedFoundersOnly, or a value this binary does not
// know (AOM SD-invite-governance.md §5.3).
func (posture DelegatedAdmission) Ceiling() (Access, bool) {
	switch posture {
	case DelegatedAdmission_DelegatedUpToReadWrite:
		return Access_ReadWrite, true
	case DelegatedAdmission_DelegatedUpToModerator:
		return Access_Moderator, true
	default:
		return Access_NotAllowed, false
	}
}

// PlanetEpoch's verbatim sign/verify (SignedBytes, VerifyCoSignature,
// AssembleEpoch, VerifyCharterContinuity, the Charter/Terms accessors) lives in
// amp.support.epoch.go — the three-layer model signs the stored Charter/Terms
// bytes directly and never re-marshals, so there is no PlanetEpoch.CanonicalBytes.

// Clone returns a new *Tag with all user-visible fields copied from v.
// Proto internals (MessageState, unknownFields, sizeCache) are freshly initialized.
// Returns nil if v is nil.
func (tagValue *Tag) Clone() *Tag {
	if tagValue == nil {
		return nil
	}
	return &Tag{
		UID_0:          tagValue.UID_0,
		UID_1:          tagValue.UID_1,
		I:              tagValue.I,
		J:              tagValue.J,
		K:              tagValue.K,
		Units:          tagValue.Units,
		ContentTypeRaw: tagValue.ContentTypeRaw,
		URI:            tagValue.URI,
		Text:           tagValue.Text,
		Data:           bytes.Clone(tagValue.Data), // deep: an attachment must not alias the source buffer
	}
}

func (tagValue *Tag) SetFromTime(t time.Time) {
	id := tag.UID_FromTime(t)
	tagValue.UID_0 = id[0]
	tagValue.UID_1 = id[1]
}

func (tagValue *Tag) SetID(uid tag.UID) {
	tagValue.UID_0 = uid[0]
	tagValue.UID_1 = uid[1]
}

// NoUID reports whether the Tag carries no identity — UID unset.
// Nil-safe: a nil *Tag reports true.
func (tagValue *Tag) NoUID() bool {
	return tagValue == nil || (tagValue.UID_0 == 0 && tagValue.UID_1 == 0)
}

// NoURI reports whether the Tag carries no reference — URI unset.
// Nil-safe: a nil *Tag reports true.
func (tagValue *Tag) NoURI() bool {
	return tagValue == nil || tagValue.URI == ""
}

func (tagValue *Tag) UID() tag.UID {
	if tagValue == nil {
		return tag.UID{}
	}
	return tag.UID{
		tagValue.UID_0,
		tagValue.UID_1,
	}
}

func (tagValue *Tag) Name() tag.Name {
	if tagValue == nil {
		return tag.Name{}
	}
	return tag.Name{
		ID:   tagValue.UID(),
		Text: tagValue.Text,
	}
}

func (tagValue *Tag) AsLabel() string {
	str := make([]byte, 0, 128)

	if tagValue.URI != "" {
		if len(str) > 0 {
			str = append(str, ',')
		}
		R := min(80, len(tagValue.URI))
		str = append(str, tagValue.URI[:R]...)
	}
	if tagValue.Text != "" {
		if len(str) > 0 {
			str = append(str, '.')
		}
		R := min(80, len(tagValue.Text))
		str = append(str, tagValue.Text[:R]...)
	}
	id := tagValue.UID()
	if id.IsSet() {
		if len(str) > 0 {
			str = append(str, '.')
		}
		str = append(str, id.AsLabel()...)
	}

	return string(str)
}
func (v *PinRequest) AsLabel() string {
	if v == nil {
		return ""
	}

	label := make([]byte, 0, 255)
	if v.URL != "" {
		label = append(label, v.URL...)
		return string(label)
	}

	if v.Selector != nil {
		label = append(label, ' ')
		label = append(label, v.Selector.AsLabel()...)
	}
	return string(label)
}

// VerbPath returns InvokeURL's path with the leading module segment stripped
// ("amp://{planet}/{module}/{verb}/..." → "{verb}/..."), or "" when the request
// carries no invoke URL.  The ONE site apps route verbs from.
func (req *Request) VerbPath() string {
	if req.InvokeURL == nil {
		return ""
	}
	path := strings.TrimLeft(req.InvokeURL.Path, "/")
	if cut := strings.IndexByte(path, '/'); cut >= 0 {
		return path[cut+1:]
	}
	return ""
}

// Verb returns the first segment of VerbPath — the invocation verb.
func (req *Request) Verb() string {
	verbPath := req.VerbPath()
	if cut := strings.IndexByte(verbPath, '/'); cut >= 0 {
		return verbPath[:cut]
	}
	return verbPath
}

// WithinFutureSkew reports whether a witnessed TxID is stamped no further into
// the future than maxSkew allows: time cannot run backward, so a further-future
// stamp is forged recency.  Compares in the seconds domain — txID.Unix() is
// attacker-controlled (~2^48 range), so a nanosecond Duration conversion could
// overflow int64 and wrap negative; plain second arithmetic cannot.
// maxSkew <= 0 applies DefaultMaxFutureSkew.  The ONE authoritative site for
// this guard (host intake, vault verify, app-level admission all call it).
func WithinFutureSkew(txID tag.UID, maxSkew time.Duration) bool {
	maxSecs := int64(maxSkew / time.Second)
	if maxSecs <= 0 {
		maxSecs = DefaultMaxFutureSkew
	}
	return txID.Unix()-time.Now().Unix() <= maxSecs
}

func (req *Request) ParseParam(paramKey string, dst any) error {
	var paramStr string
	if paramStr = req.Params.Get(paramKey); paramStr == "" {
		return status.Code_BadRequest.Errorf("missing param %q", paramKey)
	}

	switch v := dst.(type) {
	case *int:
		intVal, err := strconv.Atoi(paramStr)
		if err != nil {
			return status.Code_BadRequest.Errorf("param %q is not an int: %v", paramKey, err)
		}
		*v = intVal
	case *string:
		*v = paramStr
	default:
		return status.Code_BadRequest.Errorf("param %q is not a supported type: %T", paramKey, v)
	}

	return nil
}

// Revise applies a PinRequest revision — the opening request, or a follow-up
// tx on the open request (a follow-up revises this request; it never opens a
// child).  Current becomes the revision wholesale; InvokeURL/Params are
// re-derived only when the revision carries a URL, and Selector is replaced
// only when it carries a Selector — dropping any spans an app added from the
// URL (ParseAsAddressURL).  Atomic: every field parses first (URL, query,
// Selector), and a parse failure leaves the request untouched.
func (req *Request) Revise(pinReq *PinRequest) error {
	if pinReq == nil {
		return nil
	}

	invokeURL, params := req.InvokeURL, req.Params
	if pinReq.URL != "" {
		var err error
		if invokeURL, err = url.Parse(pinReq.URL); err != nil {
			return status.Code_BadRequest.Errorf("error parsing URL: %v", err)
		}
		if params, err = url.ParseQuery(invokeURL.RawQuery); err != nil {
			return status.Code_BadRequest.Errorf("error parsing URL query: %v", err)
		}
	}

	var selector *ItemSelector
	if pinReq.Selector != nil {
		selector = proto.Clone(pinReq.Selector).(*ItemSelector)
		if err := selector.Normalize(true); err != nil {
			return err
		}
	}

	proto.Reset(&req.Current)
	proto.Merge(&req.Current, pinReq)
	req.InvokeURL, req.Params = invokeURL, params
	if selector != nil {
		proto.Reset(&req.Selector)
		proto.Merge(&req.Selector, selector)
	}
	return nil
}

// ParseAsAddressURL interprets the request's URL as an ItemSpan and from the form:
//
//	"[scheme://]{Domain}/[{verb}/[{NodeID}/[{AttrID}/[{ItemID}]]]]"
func (req *Request) ParseAsAddressURL() error {
	if req.InvokeURL == nil {
		return status.Code_BadRequest.Errorf("missing InvokeURL")
	}

	path := req.InvokeURL.Path
	if path != "" && path[0] == '/' {
		path = path[1:]
	}

	parts := strings.SplitN(path, "/", 4)
	IDs := make([]tag.UID, 0, 4)
	for i := 1; i < len(parts); i++ { // skip verb
		part := parts[i]
		name, err := tag.Parse(part)
		if err != nil {
			return err
		}
		IDs = append(IDs, name.ID)
	}

	if len(IDs) == 0 {
		return nil
	}

	switch len(IDs) {
	case 1:
		req.Selector.AddSpan(IDs[0], tag.WildcardID(), tag.UID{}, tag.MaxID())
	case 2:
		req.Selector.AddSpan(IDs[0], IDs[1], tag.UID{}, tag.MaxID())
	case 3:
		req.Selector.AddSpan(IDs[0], IDs[1], IDs[2], IDs[2])
	}

	return nil
}

func (req *Request) FilterLabel() string {
	pinReq := &req.Current

	label := make([]byte, 0, 255)
	label = append(label, pinReq.URL...)

	if pinReq.Selector != nil {
		label = append(label, '[')
		label = append(label, pinReq.Selector.AsLabel()...)
		label = append(label, ']')
	}
	return string(label)
}

// Admits returns if any span admits the given op address (UID-interval containment).
func (req *Request) Admits(addr tag.Address) bool {
	for _, span := range req.Selector.Spans {
		nodeID := span.NodeID()
		if !nodeID.IsWildcard() && nodeID != addr.NodeID {
			continue
		}
		attrID := span.AttrID()
		if !attrID.IsWildcard() && attrID != addr.AttrID {
			continue
		}
		itemMin, itemMax := span.ItemRange()
		if addr.ItemID.CompareTo(itemMin) < 0 || addr.ItemID.CompareTo(itemMax) > 0 {
			continue
		}
		editMin, editMax := span.EditRange()
		if editMin.IsSet() && addr.EditID.CompareTo(editMin) < 0 {
			continue
		}
		if editMax.IsSet() && addr.EditID.CompareTo(editMax) > 0 {
			continue
		}

		return true
	}
	return false
}

func (span *ItemSpan) NodeID() (nodeID tag.UID) {
	return tag.UID{
		span.NodeID_0,
		span.NodeID_1,
	}
}

func (span *ItemSpan) AttrID() (attrID tag.UID) {
	return tag.UID{
		span.AttrID_0,
		span.AttrID_1,
	}
}

func (span *ItemSpan) ItemRange() (min, max tag.UID) {
	min = tag.UID{
		span.ItemID_Min_0,
		span.ItemID_Min_1,
	}
	max = tag.UID{
		span.ItemID_Max_0,
		span.ItemID_Max_1,
	}
	return
}

// EditRange returns the span's edit-axis window; an unset (zero) bound means
// the window is open on that side.
func (span *ItemSpan) EditRange() (min, max tag.UID) {
	min = tag.UID{
		span.EditID_Min_0,
		span.EditID_Min_1,
	}
	max = tag.UID{
		span.EditID_Max_0,
		span.EditID_Max_1,
	}
	return
}

func (span *ItemSpan) CompareTo(j *ItemSpan) int {
	if span.NodeID_0 < j.NodeID_0 { // NodeID
		return -1
	}
	if span.NodeID_0 > j.NodeID_0 {
		return 1
	}
	if span.NodeID_1 < j.NodeID_1 {
		return -1
	}
	if span.NodeID_1 > j.NodeID_1 {
		return 1
	}

	if span.AttrID_0 < j.AttrID_0 { // AttrID
		return -1
	}
	if span.AttrID_0 > j.AttrID_0 {
		return 1
	}
	if span.AttrID_1 < j.AttrID_1 {
		return -1
	}
	if span.AttrID_1 > j.AttrID_1 {
		return 1
	}

	if span.ItemID_Min_0 < j.ItemID_Min_0 { // ItemID Min
		return -1
	}
	if span.ItemID_Min_0 > j.ItemID_Min_0 {
		return 1
	}
	if span.ItemID_Min_1 < j.ItemID_Min_1 {
		return -1
	}
	if span.ItemID_Min_1 > j.ItemID_Min_1 {
		return 1
	}

	if span.ItemID_Max_0 < j.ItemID_Max_0 { // ItemID Max
		return -1
	}
	if span.ItemID_Max_0 > j.ItemID_Max_0 {
		return 1
	}
	if span.ItemID_Max_1 < j.ItemID_Max_1 {
		return -1
	}
	if span.ItemID_Max_1 > j.ItemID_Max_1 {
		return 1
	}

	return 0 // equal
}

func (span *ItemSpan) AsLabel() string {
	if span == nil {
		return ""
	}
	min, max := span.ItemRange()
	return fmt.Sprintf("%s/%s/%s..%s", span.NodeID().AsLabel(), span.AttrID().AsLabel(), min.AsLabel(), max.AsLabel())
}

func (sel *ItemSelector) Select(elem tag.ElementID) {
	var itemMin, itemMax tag.UID
	if elem.ItemID.IsWildcard() {
		itemMax = tag.MaxID()
	} else {
		itemMin = elem.ItemID
		itemMax = elem.ItemID
	}

	sel.AddSpan(elem.NodeID, elem.AttrID, itemMin, itemMax)
}

func (sel *ItemSelector) AddSpan(nodeID, attrID, itemIDMin, itemIDMax tag.UID) {
	span := &ItemSpan{
		NodeID_0: nodeID[0],
		NodeID_1: nodeID[1],

		AttrID_0: attrID[0],
		AttrID_1: attrID[1],

		ItemID_Min_0: itemIDMin[0],
		ItemID_Min_1: itemIDMin[1],
		ItemID_Max_0: itemIDMax[0],
		ItemID_Max_1: itemIDMax[1],

		EditsPerItem: 1,
	}

	sel.Spans = append(sel.Spans, span)
	sel.Normalized = false
}

func (sel *ItemSelector) Normalize(force bool) error {
	if !force && sel.Normalized {
		return nil
	}

	spans := sel.Spans
	N := len(spans)
	for i := 0; i < N; i++ {
		span := spans[i]

		nodeID := span.NodeID()
		if nodeID.IsNil() {
			return status.Code_BadRequest.Error("ItemSpan missing NodeID")
		}

		attrID := span.AttrID()
		if attrID.IsNil() {
			return status.Code_BadRequest.Error("ItemSpan missing AttrID")
		}

		// enforce tag.UID_1_Max
		if span.ItemID_Max_0 == tag.UID_0_Max && span.ItemID_Max_1 > tag.UID_1_Max {
			span.ItemID_Max_1 = tag.UID_1_Max
		}

		drop := false
		if span.ItemID_Min_0 == tag.UID_0_Max && span.ItemID_Min_1 > tag.UID_1_Max {
			drop = true
		} else if span.ItemID_Min_0 > span.ItemID_Max_0 || (span.ItemID_Min_0 == span.ItemID_Max_0 && span.ItemID_Min_1 > span.ItemID_Max_1) {
			drop = true
		}

		if drop {
			N--
			spans[i] = spans[N]
			i--
		}
	}

	// Reverse sort so that it plays nice with db reverse span (to get newest EditID first per item)
	sort.Slice(spans[:N], func(i, j int) bool {
		return spans[i].CompareTo(spans[j]) > 0 // REVERSE SORT
	})

	sel.Spans = spans[:N]
	sel.Normalized = true
	return nil
}

func (sel *ItemSelector) AsLabel() string {
	if sel == nil {
		return ""
	}
	N := len(sel.Spans)
	if N == 0 {
		return "{}"
	}
	parts := make([]string, 0, N)
	for _, span := range sel.Spans {
		if span == nil {
			continue
		}
		parts = append(parts, span.AsLabel())
	}
	return fmt.Sprintf("{%s}", strings.Join(parts, ", "))

}

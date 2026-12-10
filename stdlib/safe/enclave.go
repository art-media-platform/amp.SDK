package safe

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/art-media-platform/amp.SDK/stdlib/status"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
	"google.golang.org/protobuf/proto"
)

// enclave is the runtime cryptographic session.
//
// Lifecycle:
//
//	OpenEnclave() -> joins the tome's coordination point (tomeLock)
//	              -> loads SealedTome from TomeStore, unwraps its DEK via
//	                 Guard, decrypts the KeyTome into the live key index
//
//	a mutation    -> reloads the tome and folds it into the index
//	              -> applies the install or removal
//	              -> persists: fresh DEK, encrypt, wrap via Guard, Save
//
//	a read        -> first folds in a sibling handle's save, if one landed:
//	                 Load + UnwrapDEK + decrypt, so a read can return a tome error
//
//	Persist()     -> reloads and persists on request (EnclavePersister)
//
//	Close()       -> reloads and persists only while an install is unsaved
//	              -> zeros all sensitive material, leaves the tomeLock
//
// The key index is fully internal; callers interact via ImportKey, GenerateKey,
// FetchPubKey, CanSign, the crypt ops (SignRaw, EncryptSym, DecryptSym,
// OpenFromPub), and ExportSymmetricKey.  All methods are protected by a RWMutex.
type enclave struct {
	mu       sync.RWMutex
	store    TomeStore
	guard    Guard
	byRing   map[tag.UID]*ringIndex
	revision int64
	aad      []byte
	closed   bool

	// unsaved holds each installed record whose persist has not succeeded:
	// held for the next persist, refused by every key op until then
	// (SD-security-sync §20.6).  A successful persist empties it.
	unsaved map[*KeyPairRecord]struct{}

	// identity and shared coordinate the handles open on one tome; synced is
	// the shared save revision this index has folded in.
	identity any
	shared   *tomeLock
	synced   uint64
}

// ringIndex is the in-memory index for a single keyring.
// Records are kept sorted by PubKey for O(log n) lookup.
//
// A keyring may hold multiple parallel key streams distinguished by KeyType
// (e.g. a member's identity SigningKey alongside a planet-encrypt AsymmetricKey
// in a different kit).  newestByType[t] is the pub-key of the record with the
// largest TimeID among records with KeyType t.
type ringIndex struct {
	records      []*KeyPairRecord
	newestByType [KeyType_NumTypes][]byte
}

var (
	_ Enclave          = (*enclave)(nil)
	_ EnclavePersister = (*enclave)(nil)
)

// errEnclaveClosed is returned by every Enclave method once Close() has sealed the session.
var errEnclaveClosed = status.Code_Closed.Error("safe: enclave is closed")

// OpenEnclave starts a new cryptographic session.
//
// If the TomeStore has no existing SealedTome, a fresh empty index is created.
// The aad parameter is bound to every seal/unseal operation for domain separation.
// Handles opened on one tome coordinate within the process (TomeStoreIdentity),
// so a store needs a stable identity: its TomeStoreIdentity, or the store
// value itself when comparable.
func OpenEnclave(
	ctx context.Context,
	store TomeStore,
	guard Guard,
	aad []byte,
) (Enclave, error) {
	identity, shared, err := acquireTome(store)
	if err != nil {
		return nil, err
	}
	enc := &enclave{
		store:    store,
		guard:    guard,
		aad:      append([]byte(nil), aad...),
		byRing:   make(map[tag.UID]*ringIndex),
		revision: 1,
		unsaved:  make(map[*KeyPairRecord]struct{}),
		identity: identity,
		shared:   shared,
	}
	shared.mu.Lock()
	err = enc.reloadLocked(ctx)
	shared.mu.Unlock()
	if err != nil {
		Zero(enc.aad)
		releaseTome(identity)
		return nil, err
	}
	return enc, nil
}

// lockView locks the index for a read, first folding in a sibling handle's
// save when the tome's save revision moved since this index synced; unlock
// releases whichever lock it took.
func (enc *enclave) lockView() (unlock func(), err error) {
	enc.mu.RLock()
	if enc.closed || enc.synced == enc.shared.revision.Load() {
		return enc.mu.RUnlock, nil
	}
	enc.mu.RUnlock()
	enc.mu.Lock()
	if !enc.closed {
		enc.shared.mu.Lock()
		if enc.synced != enc.shared.revision.Load() {
			err = enc.reloadLocked(context.Background())
		}
		enc.shared.mu.Unlock()
	}
	if err != nil {
		enc.mu.Unlock()
		return nil, err
	}
	return enc.mu.Unlock, nil
}

// loadTomeLocked reads the tome as the store holds it now: its revision and
// records (none when no tome exists).  Caller holds shared.mu.
func (enc *enclave) loadTomeLocked(ctx context.Context) (int64, []*KeyPairRecord, error) {
	sealed, err := enc.store.Load(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("safe: failed to load SealedTome: %w", err)
	}
	if sealed == nil {
		return 0, nil, nil
	}

	dek, err := enc.guard.UnwrapDEK(ctx, sealed.WrappedDEK, enc.aad)
	if err != nil {
		return 0, nil, fmt.Errorf("safe: failed to unwrap DEK: %w", err)
	}
	defer Zero(dek)

	tomeBytes, err := OpenAEAD(dek, sealed.TomeNonce, sealed.Cipherblob, enc.aad)
	if err != nil {
		return 0, nil, fmt.Errorf("safe: failed to decrypt KeyTome: %w", err)
	}
	defer Zero(tomeBytes)

	tome := &KeyTome{}
	if err := proto.Unmarshal(tomeBytes, tome); err != nil {
		return 0, nil, fmt.Errorf("safe: failed to unmarshal KeyTome: %w", err)
	}
	return tome.Revision, tome.Keys, nil
}

// reloadLocked folds the tome as the store holds it now into the index — the
// step every mutation, and a read after a sibling's save, takes first.  The
// fold is a union: every record on disk joins, and every held record stays
// (this handle's installs, saved or not, and records it learned earlier), so
// a stale writer's tome never sheds a key from a live view; a record some
// handle removed (shared.removed) leaves, and so does a held copy that
// predates a re-install (shared.reinstalled).  A held record that differs
// from the disk record of its key and type yields to it, unless only the held
// one carries the private half.  Caller holds enc.mu (write) and shared.mu.
func (enc *enclave) reloadLocked(ctx context.Context) error {
	diskRevision, disk, err := enc.loadTomeLocked(ctx)
	if err != nil {
		return err
	}
	for _, rec := range disk {
		if err := validateKeyType(rec.KeyType); err != nil {
			for _, decoded := range disk {
				Zero(decoded.PrvKey)
			}
			return err
		}
	}
	merged := make(map[tag.UID]*ringIndex)
	for _, rec := range disk {
		if _, removed := enc.shared.removed[addressOf(rec)]; removed || !insertRecord(merged, rec) {
			Zero(rec.PrvKey)
		}
	}
	for _, ring := range enc.byRing {
		for _, held := range ring.records {
			enc.foldHeld(merged, held)
		}
	}
	enc.byRing = merged
	if diskRevision > enc.revision {
		enc.revision = diskRevision
	}
	enc.synced = enc.shared.revision.Load()
	return nil
}

// foldHeld carries one held record into merged (reloadLocked's union rule).
func (enc *enclave) foldHeld(merged map[tag.UID]*ringIndex, held *KeyPairRecord) {
	if enc.retractedLocked(addressOf(held)) {
		delete(enc.unsaved, held)
		Zero(held.PrvKey)
		return
	}
	ring := merged[recordKeyringID(held)]
	pos := -1
	if ring != nil {
		pos = ringIndexTyped(ring, held.PubKey, held.KeyType)
	}
	if pos < 0 {
		insertRecord(merged, held)
		return
	}
	onDisk := ring.records[pos]
	if recordsEqual(onDisk, held) || (len(held.PrvKey) > 0 && len(onDisk.PrvKey) == 0) {
		ring.records[pos] = held // the held pointer carries its unsaved mark
		Zero(onDisk.PrvKey)
		ring.newestByType[held.KeyType] = ringNewestPubOfType(ring, held.KeyType)
		return
	}
	delete(enc.unsaved, held)
	Zero(held.PrvKey)
}

// retractedLocked reports whether a held record of address no longer holds:
// a handle removed it, or re-installed it after this index last synced — the
// held copy then predates the removal the re-install lifted.  Caller holds
// shared.mu.
func (enc *enclave) retractedLocked(address recordAddress) bool {
	if _, removed := enc.shared.removed[address]; removed {
		return true
	}
	reinstalledAt, reinstalled := enc.shared.reinstalled[address]
	return reinstalled && reinstalledAt > enc.synced
}

// ImportKey inserts a keypair into the given keyring.
// The install is durable at return: the re-sealed tome persists BEFORE ImportKey
// reports success (the epoch-key PutKey discipline, one layer down).  Success ⟹
// the key is on disk; a persist failure returns the error and leaves the key
// held but unusable until a later persist succeeds.  An exact duplicate skips
// persistence only when no install remains unsaved.  The collision rules run
// against the tome as reloaded, so a sibling's record of the same key counts.
func (enc *enclave) ImportKey(ctx context.Context, keyringID tag.UID, kp KeyPair) error {
	enc.mu.Lock()
	defer enc.mu.Unlock()

	if enc.closed {
		return errEnclaveClosed
	}
	if err := validateKeyType(kp.Pub.KeyType); err != nil {
		return err
	}
	if len(kp.Pub.Bytes) < MinPubKeyPrefixSz {
		return status.Code_BadKeyFormat.Errorf("safe: imported public key too short (got %d bytes)", len(kp.Pub.Bytes))
	}

	enc.shared.mu.Lock()
	defer enc.shared.mu.Unlock()
	if err := enc.reloadLocked(ctx); err != nil {
		return err
	}

	timeID := kp.Pub.TimeID
	if timeID.IsNil() {
		timeID = tag.NowID()
	}

	rec := &KeyPairRecord{
		KeyringID_0:   keyringID[0],
		KeyringID_1:   keyringID[1],
		CryptoKitID_0: kp.Pub.CryptoKitID[0],
		CryptoKitID_1: kp.Pub.CryptoKitID[1],
		KeyType:       kp.Pub.KeyType,
		TimeID_0:      timeID[0],
		TimeID_1:      timeID[1],
		PubKey:        append([]byte(nil), kp.Pub.Bytes...),
		PrvKey:        append([]byte(nil), kp.Prv...),
	}
	priorRevision := enc.revision
	if err := enc.mergeRecord(rec); err != nil {
		return err
	}
	inserted := enc.revision != priorRevision
	if !inserted && len(enc.unsaved) == 0 {
		return nil // already durable duplicate
	}
	if inserted {
		address := addressOf(rec)
		if _, removed := enc.shared.removed[address]; removed {
			delete(enc.shared.removed, address) // a re-install lifts a removal
			enc.shared.reinstalled[address] = enc.shared.revision.Load()
		}
	}
	if err := enc.persistLocked(ctx); err != nil {
		if inserted {
			enc.unsaved[rec] = struct{}{}
		}
		return err
	}
	return nil
}

// GenerateKey creates a new keypair under the given keyring.
// The install is durable at return (see ImportKey): success ⟹ the key is on
// disk; a persist failure leaves it held but unusable until a later persist
// succeeds.  The guard must stay open while the handle is (an install wraps
// a fresh DEK; a read after a sibling's save unwraps the reloaded tome's
// DEK), which every in-tree flow satisfies: no session closes its guard
// before its enclave.
func (enc *enclave) GenerateKey(ctx context.Context, keyringID tag.UID, spec KeySpec) (PubKey, error) {
	enc.mu.Lock()
	defer enc.mu.Unlock()

	if enc.closed {
		return PubKey{}, errEnclaveClosed
	}

	kit, err := CryptoKit(spec.CryptoKitID)
	if err != nil {
		return PubKey{}, err
	}

	enc.shared.mu.Lock()
	defer enc.shared.mu.Unlock()
	if err := enc.reloadLocked(ctx); err != nil {
		return PubKey{}, err
	}

	size := spec.RequestedSize
	if size <= 0 {
		size = DEKSize
	}

	// Natural key collisions are astronomically unlikely.
	// Retry as a safeguard against the impossible.
	for attempt := 0; attempt < 3; attempt++ {
		kp := &KeyPair{
			Pub: PubKey{
				CryptoKitID: spec.CryptoKitID,
				KeyType:     spec.KeyType,
				TimeID:      tag.NowID(),
			},
		}
		if err := generateKeyForSpec(kit, RandReader, size, kp); err != nil {
			return PubKey{}, err
		}
		if kp.Pub.CryptoKitID != spec.CryptoKitID || kp.Pub.KeyType != spec.KeyType {
			return PubKey{}, status.Code_KeyGenerationFailed.Error("safe: Kit mutated key spec")
		}

		rec := &KeyPairRecord{
			KeyringID_0:   keyringID[0],
			KeyringID_1:   keyringID[1],
			CryptoKitID_0: kp.Pub.CryptoKitID[0],
			CryptoKitID_1: kp.Pub.CryptoKitID[1],
			KeyType:       kp.Pub.KeyType,
			TimeID_0:      kp.Pub.TimeID[0],
			TimeID_1:      kp.Pub.TimeID[1],
			PubKey:        kp.Pub.Bytes,
			PrvKey:        kp.Prv,
		}

		if err := enc.mergeRecord(rec); err != nil {
			if status.GetCode(err) == status.Code_BadKeyFormat {
				// pub-key collision — regenerate
				kp.Zero()
				continue
			}
			return PubKey{}, err
		}
		if err := enc.persistLocked(ctx); err != nil {
			enc.unsaved[rec] = struct{}{}
			return PubKey{}, err
		}
		return pubKeyFromRecord(rec), nil
	}
	return PubKey{}, status.Code_KeyGenerationFailed.Error("safe: 3 consecutive pub-key collisions during generate")
}

// RemoveKey deletes the exact (keyring, Type, PubKey) record and persists; a
// failed persist re-merges the record so the key stays held.  A removal holds
// for every handle on the tome: none restores the record (shared.removed),
// nor a copy it held from before a later re-install (shared.reinstalled).
func (enc *enclave) RemoveKey(ctx context.Context, ref *KeyRef) error {
	enc.mu.Lock()
	defer enc.mu.Unlock()

	if enc.closed {
		return errEnclaveClosed
	}
	if ref == nil || len(ref.PubKey) == 0 || ref.Type == KeyType_Unspecified {
		return status.Code_BadRequest.Error("RemoveKey: ref must name the key type and the full public key")
	}
	enc.shared.mu.Lock()
	defer enc.shared.mu.Unlock()
	if err := enc.reloadLocked(ctx); err != nil {
		return err
	}
	ringID := ref.KeyringID()
	ring := enc.byRing[ringID]
	if ring == nil {
		return status.Code_KeyringNotFound.Errorf("keyring %v not found", ringID)
	}
	pos := ringIndexTyped(ring, ref.PubKey, ref.Type)
	if pos < 0 {
		return status.Code_KeyringNotFound.Errorf("key not found in keyring %v (type: %s)", ringID, ref.Type.String())
	}
	rec := ring.records[pos]
	ring.records = append(ring.records[:pos], ring.records[pos+1:]...)
	ring.newestByType[rec.KeyType] = ringNewestPubOfType(ring, rec.KeyType)
	if len(ring.records) == 0 {
		delete(enc.byRing, ringID)
	}
	enc.revision++
	address := addressOf(rec)
	enc.shared.removed[address] = struct{}{}
	if err := enc.persistLocked(ctx); err != nil {
		delete(enc.shared.removed, address)
		if mergeErr := enc.mergeRecord(rec); mergeErr != nil {
			return fmt.Errorf("safe: RemoveKey persist failed (%v) and the record could not be restored: %w", err, mergeErr)
		}
		return err
	}
	Zero(rec.PrvKey)
	return nil
}

// FetchPubKey returns the PubKey for the referenced entry.
func (enc *enclave) FetchPubKey(ref *KeyRef) (PubKey, error) {
	unlock, err := enc.lockView()
	if err != nil {
		return PubKey{}, err
	}
	defer unlock()

	if enc.closed {
		return PubKey{}, errEnclaveClosed
	}

	rec, err := enc.fetchRecord(ref)
	if err != nil {
		return PubKey{}, err
	}
	return pubKeyFromRecord(rec), nil
}

// CanSign reports whether ref resolves to a SigningKey whose private half is held — the
// signing-capability probe self-sovereign authorship gates on.  A public-only adopted key
// (a TOFU-declared peer key, PrvKey nil) is fetchable via FetchPubKey but cannot sign, so a
// FetchPubKey success must NOT be read as "can sign."  Fails closed (false) when the enclave
// is closed, ref is unresolved, the entry is not a SigningKey, or no private half is held.
func (enc *enclave) CanSign(ref *KeyRef) bool {
	unlock, err := enc.lockView()
	if err != nil {
		return false
	}
	defer unlock()

	if enc.closed {
		return false
	}

	rec, err := enc.fetchRecord(ref)
	return err == nil && rec.KeyType == KeyType_SigningKey && len(rec.PrvKey) > 0
}

// fetchTypedRecord resolves ref, enforces enclave-not-closed, and verifies that
// the resolved record's KeyType matches wantType.  Returns the record and its
// kit on success.  Internal helper for the typed Enclave methods below.
func (enc *enclave) fetchTypedRecord(ref *KeyRef, wantType KeyType, opLabel string) (*KeyPairRecord, *Kit, error) {
	if enc.closed {
		return nil, nil, errEnclaveClosed
	}
	rec, err := enc.fetchRecord(ref)
	if err != nil {
		return nil, nil, err
	}
	if rec.KeyType != wantType {
		return nil, nil, status.Code_BadKeyFormat.Errorf("%s requires %s, got %s", opLabel, wantType.String(), rec.KeyType.String())
	}
	kit, err := CryptoKit(rec.CryptoKitID())
	if err != nil {
		return nil, nil, err
	}
	return rec, kit, nil
}

// SignRaw signs msg exactly as given — NO domain is applied.  Every call site
// must pass a registry-derived digest (SigningDigest / CoSignatureDigest /
// TxSignedDigest) or the documented MemberToken text-message exception; new
// signing contexts go through SignDomain.
func (enc *enclave) SignRaw(ref *KeyRef, msg []byte) ([]byte, error) {
	unlock, err := enc.lockView()
	if err != nil {
		return nil, err
	}
	defer unlock()

	rec, kit, err := enc.fetchTypedRecord(ref, KeyType_SigningKey, "SignRaw")
	if err != nil {
		return nil, err
	}
	if kit.Signing == nil || kit.Signing.Sign == nil {
		return nil, status.Code_Unsupported.Errorf("Kit %s does not support signing", kit.ID.String())
	}
	// A public-only adopted key (PrvKey nil — a TOFU-declared peer key) must
	// refuse here: signing with an empty private half yields a garbage
	// signature or a kit panic, never a usable one.  Callers gate on CanSign;
	// this is the enclave's own floor.
	if len(rec.PrvKey) == 0 {
		return nil, status.Code_AuthFailed.Error("SignRaw: key is held public-only (no private half)")
	}
	return kit.Signing.Sign(msg, rec.PrvKey)
}

// EncryptSym encrypts plaintext using ref's SymmetricKey.
// Output: nonce (24) || ciphertext+tag.  XChaCha20-Poly1305 is kit-agnostic.
func (enc *enclave) EncryptSym(ref *KeyRef, plaintext []byte) ([]byte, error) {
	unlock, err := enc.lockView()
	if err != nil {
		return nil, err
	}
	defer unlock()

	rec, _, err := enc.fetchTypedRecord(ref, KeyType_SymmetricKey, "EncryptSym")
	if err != nil {
		return nil, err
	}
	nonce, ct, err := SealAEAD(RandReader, rec.PrvKey, plaintext, nil)
	if err != nil {
		return nil, err
	}
	return append(nonce, ct...), nil
}

// DecryptSym decrypts a buffer produced by EncryptSym using ref's SymmetricKey.
func (enc *enclave) DecryptSym(ref *KeyRef, ciphertext []byte) ([]byte, error) {
	unlock, err := enc.lockView()
	if err != nil {
		return nil, err
	}
	defer unlock()

	rec, _, err := enc.fetchTypedRecord(ref, KeyType_SymmetricKey, "DecryptSym")
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < NonceSize {
		return nil, status.Code_DecryptFailed.Error("ciphertext too short")
	}
	return OpenAEAD(rec.PrvKey, ciphertext[:NonceSize], ciphertext[NonceSize:], nil)
}

// OpenFromPub decrypts a sealed-box ciphertext using the recipient's private
// key referenced by ref.  The ephemeral sender pubkey is parsed from the front
// of msg per the kit's wire format.  ref must reference an AsymmetricKey.
func (enc *enclave) OpenFromPub(ref *KeyRef, msg []byte) ([]byte, error) {
	unlock, err := enc.lockView()
	if err != nil {
		return nil, err
	}
	defer unlock()

	if enc.closed {
		return nil, errEnclaveClosed
	}

	rec, err := enc.fetchRecord(ref)
	if err != nil {
		return nil, err
	}
	if rec.KeyType != KeyType_AsymmetricKey {
		return nil, status.Code_BadKeyFormat.Errorf("OpenFromPub requires AsymmetricKey, got %s", rec.KeyType.String())
	}
	kit, err := CryptoKit(rec.CryptoKitID())
	if err != nil {
		return nil, err
	}
	if kit.Encrypt == nil || kit.Encrypt.Open == nil {
		return nil, status.Code_Unsupported.Errorf("Kit %s does not support asymmetric decryption", kit.ID.String())
	}
	return kit.Encrypt.Open(msg, rec.PrvKey)
}

func (enc *enclave) ExportSymmetricKey(ref *KeyRef) ([]byte, error) {
	unlock, err := enc.lockView()
	if err != nil {
		return nil, err
	}
	defer unlock()

	if enc.closed {
		return nil, errEnclaveClosed
	}

	rec, err := enc.fetchRecord(ref)
	if err != nil {
		return nil, err
	}
	if rec.KeyType != KeyType_SymmetricKey {
		return nil, status.Code_BadKeyFormat.Errorf("ExportSymmetricKey: key is %s, not symmetric", rec.KeyType.String())
	}
	if len(rec.PrvKey) == 0 {
		return nil, status.Code_BadKeyFormat.Error("ExportSymmetricKey: symmetric key has no private material")
	}

	out := make([]byte, len(rec.PrvKey))
	copy(out, rec.PrvKey)
	return out, nil
}

// Close persists any install still unsaved, then zeros sensitive material.
// Every mutation persists at its own site, so a clean handle writes nothing
// and a read-only open leaves the tome as it found it; an unsaved install is
// carried by a reload and persist like any mutation's.  A failed persist
// returns the error and keeps the handle open for a retry.
func (enc *enclave) Close(ctx context.Context) error {
	enc.mu.Lock()
	defer enc.mu.Unlock()

	if enc.closed {
		return nil
	}

	if len(enc.unsaved) > 0 {
		enc.shared.mu.Lock()
		err := enc.reloadLocked(ctx)
		if err == nil && len(enc.unsaved) > 0 {
			err = enc.persistLocked(ctx)
		}
		enc.shared.mu.Unlock()
		if err != nil {
			return err
		}
	}

	enc.zeroState()
	releaseTome(enc.identity)
	return nil
}

// Persist reloads and folds the tome, then persists the whole index — the
// route for a save the store acknowledged without writing (EnclavePersister).
func (enc *enclave) Persist(ctx context.Context) error {
	enc.mu.Lock()
	defer enc.mu.Unlock()

	if enc.closed {
		return errEnclaveClosed
	}
	enc.shared.mu.Lock()
	defer enc.shared.mu.Unlock()
	if err := enc.reloadLocked(ctx); err != nil {
		return err
	}
	return enc.persistLocked(ctx)
}

// persistLocked seals the in-memory key index into a KeyTome and saves it via
// the Guard/TomeStore pair — the ONE persist site (ImportKey, GenerateKey,
// RemoveKey, Persist, Close), each of which reloaded the index first under
// shared.mu.
// Every Save attempt bumps the shared revision (a backend may publish before
// it errs); a successful Save empties unsaved.  Caller holds enc.mu and
// shared.mu.
func (enc *enclave) persistLocked(ctx context.Context) error {
	tome := &KeyTome{
		Revision: enc.revision,
		Keys:     enc.flattenRecords(),
	}

	tomeBytes, err := proto.Marshal(tome)
	if err != nil {
		return fmt.Errorf("safe: failed to marshal KeyTome: %w", err)
	}
	defer Zero(tomeBytes)

	dek, err := GenerateDEK(RandReader)
	if err != nil {
		return err
	}
	defer Zero(dek)

	tomeNonce, cipherblob, err := SealAEAD(RandReader, dek, tomeBytes, enc.aad)
	if err != nil {
		return fmt.Errorf("safe: failed to encrypt KeyTome: %w", err)
	}

	wrappedDEK, err := enc.guard.WrapDEK(ctx, dek, enc.aad)
	if err != nil {
		return fmt.Errorf("safe: failed to wrap DEK: %w", err)
	}

	sealed := &SealedTome{
		Version:    uint32(Const_SealedTomeVersion),
		WrappedDEK: wrappedDEK,
		Purpose:    "session",
		TomeCipher: CipherName,
		TomeNonce:  tomeNonce,
		Cipherblob: cipherblob,
	}

	err = enc.store.Save(ctx, sealed)
	enc.synced = enc.shared.revision.Add(1)
	if err != nil {
		return fmt.Errorf("safe: failed to save SealedTome: %w", err)
	}
	clear(enc.unsaved)
	return nil
}

// mergeRecord inserts a single record into the index, rejecting mismatched
// (PubKey, KeyType) collisions.  Exact duplicates are ignored.  An unsaved
// record is not yet an install, so a mismatched record supersedes it: the
// re-install a caller makes once the key reads absent.  A pub-only record
// never supersedes one holding a private half; it is ignored as a duplicate
// is, and the held record waits for the next persist.  Same PubKey under
// different KeyTypes is permitted: a keyring may hold one identity SigningKey
// and one encrypt AsymmetricKey whose raw bytes happen to coincide (e.g. a
// temp bootstrap key imported under both types during invite onboarding).
//
// Must be called with enc.mu held.
func (enc *enclave) mergeRecord(rec *KeyPairRecord) error {
	ringID := recordKeyringID(rec)
	if ring := enc.byRing[ringID]; ring != nil {
		if pos := ringIndexTyped(ring, rec.PubKey, rec.KeyType); pos >= 0 {
			held := ring.records[pos]
			if recordsEqual(held, rec) {
				return nil
			}
			if _, pending := enc.unsaved[held]; !pending {
				return status.Code_BadKeyFormat.Errorf("safe: pub-key collision for keyring %s", ringID.Base32())
			}
			if len(rec.PrvKey) == 0 && len(held.PrvKey) > 0 {
				return nil // a pub-only re-install keeps the held private half
			}
			delete(enc.unsaved, held)
			Zero(held.PrvKey)
			ring.records[pos] = rec
			ring.newestByType[rec.KeyType] = ringNewestPubOfType(ring, rec.KeyType)
			enc.revision++
			return nil
		}
	}
	insertRecord(enc.byRing, rec)
	enc.revision++
	return nil
}

// insertRecord places rec in its ring's sorted index and its type's newest
// pointer, or reports false when a record of its key and type is already
// there — the one sorted-insert site (mergeRecord, reloadLocked).
func insertRecord(byRing map[tag.UID]*ringIndex, rec *KeyPairRecord) bool {
	ringID := recordKeyringID(rec)
	ring := byRing[ringID]
	if ring == nil {
		ring = &ringIndex{}
		byRing[ringID] = ring
	}
	if ringIndexTyped(ring, rec.PubKey, rec.KeyType) >= 0 {
		return false
	}
	pos := sort.Search(len(ring.records), func(i int) bool {
		return bytes.Compare(ring.records[i].PubKey, rec.PubKey) >= 0
	})
	ring.records = append(ring.records, nil)
	copy(ring.records[pos+1:], ring.records[pos:])
	ring.records[pos] = rec

	newestTID := ringNewestTimeID(ring, rec.KeyType)
	recTID := recordTimeID(rec)
	if ring.newestByType[rec.KeyType] == nil || recTID[0] > newestTID[0] ||
		(recTID[0] == newestTID[0] && recTID[1] >= newestTID[1]) {
		ring.newestByType[rec.KeyType] = rec.PubKey
	}
	return true
}

func validateKeyType(keyType KeyType) error {
	if keyType < KeyType_Unspecified || keyType >= KeyType_NumTypes {
		return status.Code_BadKeyFormat.Errorf("safe: invalid key type %d", keyType)
	}
	return nil
}

// fetchRecord returns the record matched by ref, or an error if none.  It is
// the one lookup every key op uses, so the unsaved rule lives here
// (SD-security-sync §20.6): a record whose persist has not succeeded reads
// KeyringNotFound by its own public key, and a newest-key lookup resolves the
// newest saved record instead of it.
//
// Resolution rules:
//   - ref.Type explicit + PubKey empty: returns newest record of that type.
//   - ref.Type explicit + PubKey set:   prefix lookup, type must match.
//   - ref.Type Unspecified + PubKey empty: returns newest record across any type
//     (the default for single-stream rings).
//   - ref.Type Unspecified + PubKey set:   prefix lookup, no type filter.
//
// Must be called with enc.mu held.
func (enc *enclave) fetchRecord(ref *KeyRef) (*KeyPairRecord, error) {
	if ref == nil {
		return nil, status.Code_BadRequest.Error("safe: key reference is required")
	}
	if err := validateKeyType(ref.Type); err != nil {
		return nil, err
	}
	ringID := ref.KeyringID()
	ring := enc.byRing[ringID]
	if ring == nil || len(ring.records) == 0 {
		return nil, status.Code_KeyringNotFound.Errorf("keyring %v not found", ringID)
	}
	rec := (*KeyPairRecord)(nil)
	switch {
	case len(ref.PubKey) > 0:
		if rec = ringLookupTypedPrefix(ring, ref.PubKey, ref.Type); rec == nil {
			return nil, status.Code_KeyringNotFound.Errorf("key not found in keyring %v (pubKey prefix: %x type: %s)",
				ringID, ref.PubKey, ref.Type.String())
		}
	case ref.Type != KeyType_Unspecified:
		pub := ring.newestByType[ref.Type]
		if len(pub) == 0 {
			return nil, status.Code_KeyringNotFound.Errorf("keyring %v has no %s keys", ringID, ref.Type.String())
		}
		if rec = ringLookupTyped(ring, pub, ref.Type); rec == nil {
			return nil, status.Code_KeyringNotFound.Errorf("keyring %v: %s newest pointer stale", ringID, ref.Type.String())
		}
	default:
		bestPub, _ := ringNewestAcrossTypes(ring)
		if bestPub == nil {
			return nil, status.Code_KeyringNotFound.Errorf("keyring %v has no keys", ringID)
		}
		if rec = ringLookup(ring, bestPub); rec == nil {
			return nil, status.Code_KeyringNotFound.Errorf("keyring %v: newest pointer stale", ringID)
		}
	}
	if _, pending := enc.unsaved[rec]; !pending {
		return rec, nil
	}
	if len(ref.PubKey) == 0 {
		if saved := enc.newestSaved(ring, ref.Type); saved != nil {
			return saved, nil
		}
	}
	return nil, status.Code_KeyringNotFound.Errorf("keyring %v: %s held unsaved until a persist succeeds", ringID, rec.KeyType)
}

// newestSaved returns the newest (largest TimeID) record of kt — of any type
// when kt is Unspecified — whose persist has succeeded, or nil.  Must be
// called with enc.mu held.
func (enc *enclave) newestSaved(ring *ringIndex, kt KeyType) *KeyPairRecord {
	newest := (*KeyPairRecord)(nil)
	for _, rec := range ring.records {
		if kt != KeyType_Unspecified && rec.KeyType != kt {
			continue
		}
		if _, pending := enc.unsaved[rec]; pending {
			continue
		}
		if newest == nil || recordTimeID(rec).CompareTo(recordTimeID(newest)) > 0 {
			newest = rec
		}
	}
	return newest
}

// ringNewestAcrossTypes returns the newest record's pub key across all KeyType
// streams, plus its TimeID. Returns (nil, zero-UID) if the ring has no keys.
func ringNewestAcrossTypes(ring *ringIndex) ([]byte, tag.UID) {
	var bestPub []byte
	var bestTID tag.UID
	for kt := KeyType(0); kt < KeyType_NumTypes; kt++ {
		pub := ring.newestByType[kt]
		if len(pub) == 0 {
			continue
		}
		rec := ringLookupTyped(ring, pub, kt)
		if rec == nil {
			continue
		}
		tid := recordTimeID(rec)
		if bestPub == nil || tid[0] > bestTID[0] || (tid[0] == bestTID[0] && tid[1] > bestTID[1]) {
			bestPub = pub
			bestTID = tid
		}
	}
	return bestPub, bestTID
}

// flattenRecords returns a sorted flat slice of all records for persistence.
// Must be called with enc.mu held.
func (enc *enclave) flattenRecords() []*KeyPairRecord {
	total := 0
	for _, ring := range enc.byRing {
		total += len(ring.records)
	}
	out := make([]*KeyPairRecord, 0, total)

	ringIDs := make([]tag.UID, 0, len(enc.byRing))
	for id := range enc.byRing {
		ringIDs = append(ringIDs, id)
	}
	sort.Slice(ringIDs, func(i, j int) bool {
		a, b := ringIDs[i], ringIDs[j]
		return a[0] < b[0] || (a[0] == b[0] && a[1] < b[1])
	})
	for _, id := range ringIDs {
		out = append(out, enc.byRing[id].records...)
	}
	return out
}

// zeroState clears all sensitive material. Must be called with enc.mu held.
func (enc *enclave) zeroState() {
	for _, ring := range enc.byRing {
		for _, rec := range ring.records {
			Zero(rec.PrvKey)
		}
	}
	enc.byRing = nil
	enc.unsaved = nil
	Zero(enc.aad)
	enc.closed = true
}

// Helpers

func recordKeyringID(rec *KeyPairRecord) tag.UID {
	return tag.UID{rec.KeyringID_0, rec.KeyringID_1}
}

func recordTimeID(rec *KeyPairRecord) tag.UID {
	return tag.UID{rec.TimeID_0, rec.TimeID_1}
}

func recordsEqual(a, b *KeyPairRecord) bool {
	return a.KeyType == b.KeyType &&
		a.CryptoKitID() == b.CryptoKitID() &&
		a.TimeID_0 == b.TimeID_0 &&
		a.TimeID_1 == b.TimeID_1 &&
		bytes.Equal(a.PubKey, b.PubKey) &&
		bytes.Equal(a.PrvKey, b.PrvKey)
}

func ringLookup(ring *ringIndex, pubKey []byte) *KeyPairRecord {
	pos := sort.Search(len(ring.records), func(i int) bool {
		return bytes.Compare(ring.records[i].PubKey, pubKey) >= 0
	})
	if pos < len(ring.records) && bytes.Equal(ring.records[pos].PubKey, pubKey) {
		return ring.records[pos]
	}
	return nil
}

// ringLookupTyped returns the record with both an exact PubKey match and the
// requested KeyType, scanning the small run of same-PubKey siblings.
func ringLookupTyped(ring *ringIndex, pubKey []byte, kt KeyType) *KeyPairRecord {
	pos := sort.Search(len(ring.records), func(i int) bool {
		return bytes.Compare(ring.records[i].PubKey, pubKey) >= 0
	})
	for i := pos; i < len(ring.records) && bytes.Equal(ring.records[i].PubKey, pubKey); i++ {
		if ring.records[i].KeyType == kt {
			return ring.records[i]
		}
	}
	return nil
}

// ringLookupTypedPrefix returns the first record whose PubKey starts with the
// given prefix and (if kt != Unspecified) matches the requested KeyType.
func ringLookupTypedPrefix(ring *ringIndex, prefix []byte, kt KeyType) *KeyPairRecord {
	pos := sort.Search(len(ring.records), func(i int) bool {
		return bytes.Compare(ring.records[i].PubKey, prefix) >= 0
	})
	for i := pos; i < len(ring.records); i++ {
		if !bytes.HasPrefix(ring.records[i].PubKey, prefix) {
			break
		}
		if kt == KeyType_Unspecified || ring.records[i].KeyType == kt {
			return ring.records[i]
		}
	}
	return nil
}

// ringIndexTyped returns the position of the record with exactly pubKey and kt,
// or -1.
func ringIndexTyped(ring *ringIndex, pubKey []byte, kt KeyType) int {
	pos := sort.Search(len(ring.records), func(i int) bool {
		return bytes.Compare(ring.records[i].PubKey, pubKey) >= 0
	})
	for i := pos; i < len(ring.records) && bytes.Equal(ring.records[i].PubKey, pubKey); i++ {
		if ring.records[i].KeyType == kt {
			return i
		}
	}
	return -1
}

// ringNewestPubOfType scans the ring for the newest (largest TimeID) record of
// kt — the newestByType pointer after a removal; nil when none remain.
func ringNewestPubOfType(ring *ringIndex, kt KeyType) []byte {
	newest := (*KeyPairRecord)(nil)
	for _, rec := range ring.records {
		if rec.KeyType != kt {
			continue
		}
		if newest == nil || recordTimeID(rec).CompareTo(recordTimeID(newest)) > 0 {
			newest = rec
		}
	}
	if newest == nil {
		return nil
	}
	return newest.PubKey
}

func ringNewestTimeID(ring *ringIndex, kt KeyType) tag.UID {
	pub := ring.newestByType[kt]
	if len(pub) == 0 {
		return tag.UID{}
	}
	rec := ringLookupTyped(ring, pub, kt)
	if rec == nil {
		return tag.UID{}
	}
	return recordTimeID(rec)
}

func pubKeyFromRecord(rec *KeyPairRecord) PubKey {
	return PubKey{
		CryptoKitID: rec.CryptoKitID(),
		KeyType:     rec.KeyType,
		TimeID:      recordTimeID(rec),
		Bytes:       append([]byte(nil), rec.PubKey...),
	}
}

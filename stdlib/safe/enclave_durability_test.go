package safe_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/art-media-platform/amp.SDK/stdlib/safe"
	_ "github.com/art-media-platform/amp.SDK/stdlib/safe/poly25519"
	"github.com/art-media-platform/amp.SDK/stdlib/status"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

func enclaveImportPair() safe.KeyPair {
	return safe.KeyPair{
		Pub: safe.PubKey{
			CryptoKitID: safe.Crypto.Poly25519.ID,
			KeyType:     safe.KeyType_SymmetricKey,
			TimeID:      tag.NowID(),
			Bytes:       bytes.Repeat([]byte{0x51}, 32),
		},
		Prv: bytes.Repeat([]byte{0x64}, 32),
	}
}

// An import whose persist fails stays held in memory; an exact duplicate of it
// must retry the persist, report each failure, and succeed only once the tome
// on disk holds the key.
func TestEnclave_ImportFailedPersistRetryDurable(t *testing.T) {
	for _, failures := range []int{1, 2} {
		t.Run(fmt.Sprintf("Save/%d", failures), func(t *testing.T) {
			ctx := context.Background()
			inner := safe.NewLocalTomeStore(filepath.Join(t.TempDir(), "enclave.tome"))
			store := &faultTomeStore{inner: inner}
			guard := safe.NewFileGuard([]byte("test pass"), []byte("import retry"))
			defer guard.Close()
			enc, err := safe.OpenEnclave(ctx, store, guard, []byte("import retry"))
			if err != nil {
				t.Fatal(err)
			}
			defer enc.Close(ctx)
			ringID := tag.NewID()
			pair := enclaveImportPair()
			store.failSaves = failures
			for attempt := 0; attempt < failures; attempt++ {
				if err := enc.ImportKey(ctx, ringID, pair); err == nil {
					if attempt == 0 {
						t.Fatal("initial injected persistence failure did not occur")
					}
					t.Errorf("attempt %d reported success while persistence still fails", attempt+1)
				}
			}
			if err := enc.ImportKey(ctx, ringID, pair); err != nil {
				t.Fatalf("retry after persistence recovers: %v", err)
			}

			// A fresh reader opens the actual file without closing the writer first.
			reopened, err := safe.OpenEnclave(ctx, inner, guard, []byte("import retry"))
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close(ctx)
			ref := &safe.KeyRef{Type: safe.KeyType_SymmetricKey}
			ref.SetKeyringID(ringID)
			key, err := reopened.ExportSymmetricKey(ref)
			if err != nil {
				t.Fatalf("successful retry did not persist the key: %v", err)
			}
			safe.Zero(key)
		})
	}
}

// A GenerateKey whose Save fails leaves its key held; the next exact duplicate
// import must carry that key to disk before it reports success.
func TestEnclave_DuplicateCarriesFailedGenerationToDisk(t *testing.T) {
	ctx := context.Background()
	inner := safe.NewLocalTomeStore(filepath.Join(t.TempDir(), "enclave.tome"))
	store := &faultTomeStore{inner: inner}
	guard := safe.NewFileGuard([]byte("test pass"), []byte("generate retry"))
	defer guard.Close()
	enc, err := safe.OpenEnclave(ctx, store, guard, []byte("generate retry"))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close(ctx)
	baselineRing := tag.NewID()
	pair := enclaveImportPair()
	if err := enc.ImportKey(ctx, baselineRing, pair); err != nil {
		t.Fatal(err)
	}
	generatedRing := tag.NewID()
	store.failSaves = 1
	if _, err := enc.GenerateKey(ctx, generatedRing, safe.KeySpec{
		CryptoKitID: safe.Crypto.Poly25519.ID,
		KeyType:     safe.KeyType_SigningKey,
	}); err == nil {
		t.Fatal("GenerateKey reported success despite failed Save")
	}
	if err := enc.ImportKey(ctx, baselineRing, pair); err != nil {
		t.Fatalf("duplicate after failed generation: %v", err)
	}
	reopened, err := safe.OpenEnclave(ctx, inner, guard, []byte("generate retry"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(ctx)
	ref := &safe.KeyRef{Type: safe.KeyType_SigningKey}
	ref.SetKeyringID(generatedRing)
	if !reopened.CanSign(ref) {
		t.Fatal("duplicate reported success while generated private key remained unsaved")
	}
}

// faultRig is an enclave over a Save-failing store, plus a reader of the tome
// on disk — the state a restart after a crash would load.
type faultRig struct {
	ctx   context.Context
	inner safe.TomeStore
	store *faultTomeStore
	guard safe.Guard
	enc   safe.Enclave
}

func newFaultRig(t *testing.T) *faultRig {
	ctx := context.Background()
	inner := safe.NewLocalTomeStore(filepath.Join(t.TempDir(), "enclave.tome"))
	guard := safe.NewFileGuard([]byte("test pass"), []byte("unsaved"))
	t.Cleanup(func() { guard.Close() })
	store := &faultTomeStore{inner: inner}
	enc, err := safe.OpenEnclave(ctx, store, guard, []byte("unsaved"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { enc.Close(ctx) })
	return &faultRig{
		ctx:   ctx,
		inner: inner,
		store: store,
		guard: guard,
		enc:   enc,
	}
}

func (rig *faultRig) onDisk(t *testing.T, ref *safe.KeyRef) bool {
	reader, err := safe.OpenEnclave(rig.ctx, rig.inner, rig.guard, []byte("unsaved"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close(rig.ctx)
	_, err = reader.FetchPubKey(ref)
	return err == nil
}

// persistOther drives one successful persist through an unrelated install.
func (rig *faultRig) persistOther(t *testing.T) {
	if err := rig.enc.ImportKey(rig.ctx, tag.NewID(), enclaveImportPair()); err != nil {
		t.Fatalf("unrelated install: %v", err)
	}
}

// A GenerateKey whose Save fails keeps its key held but unusable — no
// signature, no fetch — until a later persist puts it on disk
// (SD-security-sync §20.6 item 10; probe P6 of the V3 enclave review).
func TestEnclave_FailedGenerateUnusableUntilSaved(t *testing.T) {
	rig := newFaultRig(t)
	ringID := tag.NewID()
	ref := &safe.KeyRef{Type: safe.KeyType_SigningKey}
	ref.SetKeyringID(ringID)
	rig.store.failSaves = 1
	if _, err := rig.enc.GenerateKey(rig.ctx, ringID, safe.KeySpec{
		CryptoKitID: safe.Crypto.Poly25519.ID,
		KeyType:     safe.KeyType_SigningKey,
	}); err == nil {
		t.Fatal("GenerateKey reported success despite failed Save")
	}
	_, signErr := rig.enc.SignRaw(ref, []byte("digest"))
	_, fetchErr := rig.enc.FetchPubKey(ref)
	canSign := rig.enc.CanSign(ref)
	saved := rig.onDisk(t, ref)
	if canSign || signErr == nil || fetchErr == nil {
		t.Fatalf("unsaved key usable: CanSign=%v SignRaw err=%v FetchPubKey err=%v on disk=%v",
			canSign, signErr, fetchErr, saved)
	}
	if !status.IsError(fetchErr, status.Code_KeyringNotFound) {
		t.Fatalf("unsaved key must read absent (KeyringNotFound), got %v", fetchErr)
	}
	if saved {
		t.Fatal("premise void: the failed Save put the key on disk")
	}

	rig.persistOther(t)
	if !rig.enc.CanSign(ref) {
		t.Fatal("key unusable after a persist carried it to disk")
	}
	if _, err := rig.enc.SignRaw(ref, []byte("digest")); err != nil {
		t.Fatalf("SignRaw after save: %v", err)
	}
	if !rig.onDisk(t, ref) {
		t.Fatal("the successful persist did not carry the held key to disk")
	}
}

// An unsaved EncryptKey receives no wrap: its own public key does not resolve
// (an unwrap refuses), and a type-only ref — the genesis founder lookup —
// resolves the newest SAVED key of the type, never the unsaved one shadowing
// it.  After a persist the new key is the newest.
func TestEnclave_UnsavedEncryptKeyReceivesNoWrap(t *testing.T) {
	rig := newFaultRig(t)
	ringID := tag.NewID()
	saved, err := rig.enc.GenerateKey(rig.ctx, ringID, safe.KeySpec{
		CryptoKitID: safe.Crypto.Poly25519.ID,
		KeyType:     safe.KeyType_AsymmetricKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	kit, err := safe.CryptoKit(safe.Crypto.Poly25519.ID)
	if err != nil {
		t.Fatal(err)
	}
	pair := safe.KeyPair{
		Pub: safe.PubKey{
			CryptoKitID: kit.ID,
			KeyType:     safe.KeyType_AsymmetricKey,
			TimeID:      tag.NowID(),
		},
	}
	if err := kit.Encrypt.Generate(rand.Reader, &pair); err != nil {
		t.Fatal(err)
	}
	rig.store.failSaves = 1
	if err := rig.enc.ImportKey(rig.ctx, ringID, pair); err == nil {
		t.Fatal("ImportKey reported success despite failed Save")
	}
	newest := &safe.KeyRef{Type: safe.KeyType_AsymmetricKey}
	newest.SetKeyringID(ringID)
	exact := &safe.KeyRef{Type: safe.KeyType_AsymmetricKey, PubKey: pair.Pub.Bytes}
	exact.SetKeyringID(ringID)
	box, err := safe.SealFor(kit.ID, pair.Pub.Bytes, []byte("planet key"))
	if err != nil {
		t.Fatal(err)
	}
	if pub, err := rig.enc.FetchPubKey(newest); err != nil || !bytes.Equal(pub.Bytes, saved.Bytes) {
		t.Fatalf("type-only ref must resolve the saved key while the newer one is unsaved: err=%v, unsaved returned: %v",
			err, err == nil && bytes.Equal(pub.Bytes, pair.Pub.Bytes))
	}
	if _, err := rig.enc.FetchPubKey(exact); err == nil {
		t.Fatal("the unsaved EncryptKey resolved by its own public key")
	}
	if _, err := rig.enc.OpenFromPub(exact, box); err == nil {
		t.Fatal("OpenFromPub opened a wrap with an unsaved key")
	}

	rig.persistOther(t)
	pub, err := rig.enc.FetchPubKey(newest)
	if err != nil || !bytes.Equal(pub.Bytes, pair.Pub.Bytes) {
		t.Fatalf("newest EncryptKey after save: err=%v", err)
	}
	if _, err := rig.enc.OpenFromPub(exact, box); err != nil {
		t.Fatalf("OpenFromPub after save: %v", err)
	}
	if !rig.onDisk(t, exact) {
		t.Fatal("the held EncryptKey is not on disk after the persist")
	}
}

// A re-install of a key whose first install failed to save supersedes the
// unsaved record and reaches disk.  The FetchPubKey-first caller imports with
// a zero TimeID, stamped fresh per call (probe P5); two fixed, distinct
// TimeIDs stand in for those stamps.
func TestEnclave_ReinstallSupersedesUnsaved(t *testing.T) {
	rig := newFaultRig(t)
	ringID := tag.NewID()
	pair := enclaveImportPair()
	reinstall := pair
	reinstall.Pub.TimeID = tag.UID{pair.Pub.TimeID[0], pair.Pub.TimeID[1] + 1}
	ref := &safe.KeyRef{Type: pair.Pub.KeyType}
	ref.SetKeyringID(ringID)
	rig.store.failSaves = 1
	if err := rig.enc.ImportKey(rig.ctx, ringID, pair); err == nil {
		t.Fatal("ImportKey reported success despite failed Save")
	}
	if _, err := rig.enc.FetchPubKey(ref); err == nil {
		t.Fatal("unsaved import resolved")
	}
	if err := rig.enc.ImportKey(rig.ctx, ringID, reinstall); err != nil {
		t.Fatalf("re-install after the key read absent: %v", err)
	}
	if _, err := rig.enc.FetchPubKey(ref); err != nil {
		t.Fatalf("re-installed key: %v", err)
	}
	if !rig.onDisk(t, ref) {
		t.Fatal("re-installed key not on disk")
	}
}

// faultGuard delegates to a real Guard but fails the next failWraps WrapDEK
// calls.
type faultGuard struct {
	safe.Guard
	failWraps int
}

var errInjectedWrap = errors.New("faultGuard: injected WrapDEK failure")

func (guard *faultGuard) WrapDEK(ctx context.Context, dek, aad []byte) (*safe.WrappedDEK, error) {
	if guard.failWraps > 0 {
		guard.failWraps--
		return nil, errInjectedWrap
	}
	return guard.Guard.WrapDEK(ctx, dek, aad)
}

// A persist whose WrapDEK fails reports the failure and saves nothing: the
// import returns the error, and the tome on disk is the last good one, without
// the key.
func TestEnclave_WrapDEKFailureSavesNothing(t *testing.T) {
	ctx := context.Background()
	inner := safe.NewLocalTomeStore(filepath.Join(t.TempDir(), "enclave.tome"))
	base := safe.NewFileGuard([]byte("test pass"), []byte("wrap fault"))
	defer base.Close()
	guard := &faultGuard{
		Guard: base,
	}
	enc, err := safe.OpenEnclave(ctx, inner, guard, []byte("wrap fault"))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close(ctx)
	if err := enc.ImportKey(ctx, tag.NewID(), enclaveImportPair()); err != nil {
		t.Fatalf("baseline install: %v", err)
	}
	ringID := tag.NewID()
	ref := &safe.KeyRef{Type: safe.KeyType_SymmetricKey}
	ref.SetKeyringID(ringID)
	guard.failWraps = 1
	if err := enc.ImportKey(ctx, ringID, enclaveImportPair()); !errors.Is(err, errInjectedWrap) {
		t.Fatalf("ImportKey with a failing WrapDEK returned %v, want the wrap error", err)
	}
	reader, err := safe.OpenEnclave(ctx, inner, base, []byte("wrap fault"))
	if err != nil {
		t.Fatalf("the tome on disk does not open after a failed wrap: %v", err)
	}
	defer reader.Close(ctx)
	if _, err := reader.FetchPubKey(ref); err == nil {
		t.Fatal("a persist with a failed WrapDEK put the key on disk")
	}
}

// A pub-only re-import over an unsaved full keypair keeps the private half: it
// carries less than the held record, so the held record stays and the persist
// the import drives carries it to disk (SD-security-sync §20.6).
func TestEnclave_PubOnlyReimportKeepsUnsavedPrivate(t *testing.T) {
	rig := newFaultRig(t)
	kit, err := safe.CryptoKit(safe.Crypto.Poly25519.ID)
	if err != nil {
		t.Fatal(err)
	}
	pair := safe.KeyPair{
		Pub: safe.PubKey{
			CryptoKitID: kit.ID,
			KeyType:     safe.KeyType_SigningKey,
			TimeID:      tag.NowID(),
		},
	}
	if err := kit.Signing.Generate(rand.Reader, &pair); err != nil {
		t.Fatal(err)
	}
	ringID := tag.NewID()
	ref := &safe.KeyRef{Type: safe.KeyType_SigningKey, PubKey: pair.Pub.Bytes}
	ref.SetKeyringID(ringID)
	rig.store.failSaves = 1
	if err := rig.enc.ImportKey(rig.ctx, ringID, pair); err == nil {
		t.Fatal("ImportKey reported success despite failed Save")
	}
	pubOnly := safe.KeyPair{
		Pub: pair.Pub,
	}
	pubOnly.Pub.TimeID = tag.UID{pair.Pub.TimeID[0], pair.Pub.TimeID[1] + 1}
	if err := rig.enc.ImportKey(rig.ctx, ringID, pubOnly); err != nil {
		t.Fatalf("pub-only re-import: %v", err)
	}
	if !rig.enc.CanSign(ref) {
		t.Fatal("a pub-only re-import discarded the held private half")
	}
	reader, err := safe.OpenEnclave(rig.ctx, rig.inner, rig.guard, []byte("unsaved"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close(rig.ctx)
	if !reader.CanSign(ref) {
		t.Fatal("the tome on disk lacks the private half after the re-import's persist")
	}
}

// Every read rejects a nil reference, and an out-of-range type cannot address or install a key.
func TestEnclave_InvalidKeyRef(t *testing.T) {
	store, guard := siblingRig(t)
	enc := openCloseTestEnclave(t, store, guard)
	defer closeHandle(t, enc)
	ringID := tag.NewID()
	pub := generateSigningKey(t, enc, ringID)
	if enc.CanSign(nil) {
		t.Error("CanSign(nil) succeeded")
	}
	for _, op := range []struct {
		name string
		call func(*safe.KeyRef, []byte) ([]byte, error)
	}{
		{"SignRaw", enc.SignRaw},
		{"OpenFromPub", enc.OpenFromPub},
		{"EncryptSym", enc.EncryptSym},
		{"DecryptSym", enc.DecryptSym},
	} {
		if _, err := op.call(nil, nil); status.GetCode(err) != status.Code_BadRequest {
			t.Errorf("%s(nil) = %v, want BadRequest", op.name, err)
		}
	}
	if _, err := enc.ExportSymmetricKey(nil); status.GetCode(err) != status.Code_BadRequest {
		t.Errorf("ExportSymmetricKey(nil) = %v, want BadRequest", err)
	}
	if _, err := enc.FetchPubKey(nil); status.GetCode(err) != status.Code_BadRequest {
		t.Errorf("FetchPubKey(nil) = %v, want BadRequest", err)
	}
	ref := &safe.KeyRef{}
	ref.SetKeyringID(ringID)
	for _, keyType := range []safe.KeyType{4, 9, -1} {
		ref.Type = keyType
		if _, err := enc.FetchPubKey(ref); status.GetCode(err) != status.Code_BadKeyFormat {
			t.Errorf("FetchPubKey(type=%d) = %v, want BadKeyFormat", ref.Type, err)
		}
	}
	bad := pub
	bad.KeyType = 9
	if err := enc.ImportKey(t.Context(), ringID, safe.KeyPair{Pub: bad}); status.GetCode(err) != status.Code_BadKeyFormat {
		t.Errorf("ImportKey(type=9) = %v, want BadKeyFormat", err)
	}
	ref.Type = pub.KeyType
	ref.PubKey = pub.Bytes
	if _, err := enc.SignRaw(ref, []byte("message")); err != nil {
		t.Fatalf("SignRaw with the existing key: %v", err)
	}
}

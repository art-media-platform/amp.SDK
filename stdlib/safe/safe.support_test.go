package safe

import (
	"bytes"
	crypto_rand "crypto/rand"
	"math/big"
	math_rand "math/rand"
	"testing"

	"github.com/art-media-platform/amp.SDK/stdlib/status"
)

var gTesting *testing.T

func CryptoKitTest(kitToTest CryptoKitID, t *testing.T) {
	gTesting = t

	for i := 0; i < 5; i++ {
		kit, err := CryptoKit(kitToTest)
		if err != nil {
			gTesting.Fatal(err)
		}
		testKit(kit)
	}
}

func testKit(kit *Kit) {
	msgLen := 0

	for i := int64(1); i < 37; i++ {
		testKitWithSizes(kit, msgLen)
		step, _ := crypto_rand.Int(crypto_rand.Reader, big.NewInt(7+37*i))
		msgLen += int(step.Int64())
	}
}

func testKitWithSizes(kit *Kit, msgLen int) {
	msg := make([]byte, msgLen)
	badMsg := make([]byte, msgLen)

	crypto_rand.Read(msg)

	msgOrig := make([]byte, msgLen)
	copy(msgOrig, msg)

	reader := crypto_rand.Reader

	if !bytes.Equal(msgOrig, msg) {
		gTesting.Fatal("initial msg check failed!?")
	}

	var crypt []byte

	/*****************************************************
	** Symmetric test (kit-agnostic — uses package-level AEAD primitives)
	**/
	{
		symKey := make([]byte, DEKSize)
		crypto_rand.Read(symKey)

		nonce, ct, err := SealAEAD(reader, symKey, msgOrig, nil)
		if err != nil {
			gTesting.Fatal(err)
		}
		crypt = append(nonce, ct...)

		if len(badMsg) != len(crypt) {
			badMsg = make([]byte, len(crypt))
		}

		msg, err = OpenAEAD(symKey, crypt[:NonceSize], crypt[NonceSize:], nil)
		if err != nil {
			gTesting.Fatal(err)
		}
		if !bytes.Equal(msg, msgOrig) {
			gTesting.Fatal("symmetric decrypt failed check")
		}

		for k := 0; k < 100; k++ {
			rndPos := math_rand.Int31n(int32(len(crypt)))
			rndAdj := 1 + byte(math_rand.Int31n(254))
			copy(badMsg, crypt)
			badMsg[rndPos] += rndAdj

			_, err = OpenAEAD(symKey, badMsg[:NonceSize], badMsg[NonceSize:], nil)
			if err == nil {
				gTesting.Fatal("there should have been a decryption error!")
			}
		}
	}

	/*****************************************************
	** Sealed-box test (EncryptOps capability — anonymous sender)
	**/
	if kit.Encrypt != nil && kit.Encrypt.Seal != nil && kit.Encrypt.Open != nil && kit.Encrypt.Generate != nil {
		recipient := KeyPair{Pub: PubKey{KeyType: KeyType_AsymmetricKey, CryptoKitID: kit.ID}}
		if err := kit.Encrypt.Generate(reader, &recipient); err != nil {
			gTesting.Fatal(err)
		}

		var err error
		crypt, err = kit.Encrypt.Seal(reader, msgOrig, recipient.Pub.Bytes)
		if err != nil {
			gTesting.Fatal(err)
		}

		if len(badMsg) != len(crypt) {
			badMsg = make([]byte, len(crypt))
		}

		msg, err = kit.Encrypt.Open(crypt, recipient.Prv)
		if err != nil {
			gTesting.Fatal(err)
		}
		if !bytes.Equal(msg, msgOrig) {
			gTesting.Fatal("sealed-box roundtrip failed check")
		}

		for k := 0; k < 100; k++ {
			rndPos := math_rand.Int31n(int32(len(crypt)))
			rndAdj := 1 + byte(math_rand.Int31n(254))
			copy(badMsg, crypt)
			badMsg[rndPos] += rndAdj

			_, err = kit.Encrypt.Open(badMsg, recipient.Prv)
			if err == nil {
				gTesting.Fatal("there should have been a decryption error!")
			}
		}
	}

	/*****************************************************
	** Signing test (SignOps capability)
	**/
	if kit.Signing != nil && kit.Signing.Sign != nil && kit.Signing.Verify != nil && kit.Signing.Generate != nil {
		kp := KeyPair{Pub: PubKey{KeyType: KeyType_SigningKey, CryptoKitID: kit.ID}}
		if err := kit.Signing.Generate(reader, &kp); err != nil {
			gTesting.Fatal(err)
		}

		var err error
		crypt, err = kit.Signing.Sign(msgOrig, kp.Prv)
		if err != nil {
			gTesting.Fatal(err)
		}

		if err := kit.Signing.Verify(crypt, msgOrig, kp.Pub.Bytes); err != nil {
			gTesting.Fatal(err)
		}

		if len(badMsg) != len(crypt) {
			badMsg = make([]byte, len(crypt))
		}

		for k := 0; k < 100; k++ {
			rndPos := math_rand.Int31n(int32(len(crypt)))
			rndAdj := 1 + byte(math_rand.Int31n(254))
			copy(badMsg, crypt)
			badMsg[rndPos] += rndAdj

			err = kit.Signing.Verify(badMsg, msgOrig, kp.Pub.Bytes)
			if err == nil {
				gTesting.Fatal("there should have been a sig failed error!")
			}
		}
	}
}

// A kit ID keeps the first descriptor registered under it and accepts repeat registration of that descriptor.
func TestRegistry_KitIdentity(t *testing.T) {
	reg := newRegistry[CryptoKitID, Kit]("CryptoKit")
	first := &Kit{ID: Crypto.P256.ID}
	for i := 0; i < 2; i++ {
		if err := reg.Register(first.ID, first); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.Register(first.ID, &Kit{ID: first.ID}); status.GetCode(err) != status.Code_AlreadyExists {
		t.Fatalf("conflicting registration = %v, want AlreadyExists", err)
	}
	if got, err := reg.Get(first.ID); err != nil || got != first {
		t.Fatalf("Get retained the first kit=%t, err=%v", got == first, err)
	}
}

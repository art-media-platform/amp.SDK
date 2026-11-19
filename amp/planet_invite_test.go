package amp_test

import (
	"testing"
	"time"

	"github.com/art-media-platform/amp.SDK/amp"
)

// TestPlanetInvite_IsExpired_ZeroNeverExpires — ExpiresAt of 0 means the
// issuer opted out of the bootstrap TTL.  Should never report expired.
func TestPlanetInvite_IsExpired_ZeroNeverExpires(t *testing.T) {
	invite := &amp.PlanetInvite{ExpiresAt: 0}
	if invite.IsExpired(time.Now()) {
		t.Error("ExpiresAt=0 must never be expired")
	}
	farFuture := time.Now().Add(100 * 365 * 24 * time.Hour)
	if invite.IsExpired(farFuture) {
		t.Error("ExpiresAt=0 must never be expired even decades on")
	}
}

// TestPlanetInvite_IsExpired_NilSafe — a nil invite is treated as expired so
// callers can chain unconditionally without segfault risk.
func TestPlanetInvite_IsExpired_NilSafe(t *testing.T) {
	var invite *amp.PlanetInvite
	if !invite.IsExpired(time.Now()) {
		t.Error("nil invite must be reported as expired")
	}
}

// TestPlanetInvite_IsExpired_BoundaryEquality — ExpiresAt exactly equal to
// now() is NOT expired.  Strict `>` semantics: the last second of validity
// belongs to the invite.
func TestPlanetInvite_IsExpired_BoundaryEquality(t *testing.T) {
	expiry := time.Unix(1_700_000_000, 0)
	invite := &amp.PlanetInvite{ExpiresAt: expiry.Unix()}

	if invite.IsExpired(expiry) {
		t.Error("now == ExpiresAt must NOT be reported as expired (strict >)")
	}
	if !invite.IsExpired(expiry.Add(time.Second)) {
		t.Error("now == ExpiresAt + 1s must be reported as expired")
	}
	if invite.IsExpired(expiry.Add(-time.Second)) {
		t.Error("now == ExpiresAt - 1s must NOT be reported as expired")
	}
}

// TestVaultConfig_BootstrapTTL_DefaultAndOverride — nil config and zero field both
// fall through to DefaultBootstrapTTL; non-zero override takes precedence.
func TestVaultConfig_BootstrapTTL_DefaultAndOverride(t *testing.T) {
	defaultTTL := time.Duration(amp.DefaultBootstrapTTL) * time.Second

	if got := (*amp.VaultConfig)(nil).BootstrapTTL(); got != defaultTTL {
		t.Errorf("nil VaultConfig: got %v want %v", got, defaultTTL)
	}
	if got := (&amp.VaultConfig{}).BootstrapTTL(); got != defaultTTL {
		t.Errorf("zero VaultConfig: got %v want %v", got, defaultTTL)
	}
	if got := (&amp.VaultConfig{BootstrapTTLSecs: -5}).BootstrapTTL(); got != defaultTTL {
		t.Errorf("negative override must fall through to default: got %v want %v", got, defaultTTL)
	}

	override := int64(3600)
	want := time.Hour
	if got := (&amp.VaultConfig{BootstrapTTLSecs: override}).BootstrapTTL(); got != want {
		t.Errorf("explicit 3600s override: got %v want %v", got, want)
	}
}

// A root Admin's invite posture maps each value to its ceiling; FoundersOnly
// and a value this binary does not know follow no root Admin's invite.
func TestDelegatedAdmission_Ceiling(t *testing.T) {
	cases := []struct {
		posture  amp.DelegatedAdmission
		ceiling  amp.Access
		followed bool
	}{
		{amp.DelegatedAdmission_DelegatedUpToReadWrite, amp.Access_ReadWrite, true},
		{amp.DelegatedAdmission_DelegatedUpToModerator, amp.Access_Moderator, true},
		{amp.DelegatedAdmission_DelegatedFoundersOnly, amp.Access_NotAllowed, false},
		{amp.DelegatedAdmission(7), amp.Access_NotAllowed, false},
	}
	for _, tc := range cases {
		ceiling, followed := tc.posture.Ceiling()
		if ceiling != tc.ceiling || followed != tc.followed {
			t.Errorf("%v.Ceiling() = (%v, %v), want (%v, %v)", tc.posture, ceiling, followed, tc.ceiling, tc.followed)
		}
	}
}

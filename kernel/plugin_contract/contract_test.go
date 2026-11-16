package contract_test

import (
	"errors"
	"testing"

	contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"
)

func validManifest() contract.Manifest {
	return contract.Manifest{
		APIVersion:  contract.APIVersion,
		Kind:        contract.KindPlugin,
		Name:        "demo",
		Version:     "0.0.0",
		Type:        contract.PluginTypeObserver,
		Permissions: []string{contract.PermAuditWrite},
	}
}

func TestManifestValidateAcceptsFrozenPermissions(t *testing.T) {
	m := validManifest()
	if err := m.Validate(); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
}

func TestManifestValidateRejectsUnfrozenPermission(t *testing.T) {
	m := validManifest()
	m.Permissions = []string{"settlement.write"}
	if err := m.Validate(); err == nil {
		t.Fatal("expected unknown permission to be rejected")
	} else if !errors.Is(err, contract.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
}

func TestManifestValidateRejectsVersionMismatch(t *testing.T) {
	m := validManifest()
	m.APIVersion = "gitee.com/shenzhen-renaijiao-network_0/tvep/v9"
	if err := m.Validate(); !errors.Is(err, contract.ErrVersionMismatch) {
		t.Fatalf("expected ErrVersionMismatch, got %v", err)
	}
}

func TestErrorCodesRoundTrip(t *testing.T) {
	sentinels := []error{
		contract.ErrActorNotFound,
		contract.ErrInvalidActor,
		contract.ErrCredentialInvalid,
		contract.ErrInvalidQuery,
		contract.ErrInvalidManifest,
		contract.ErrPermissionDenied,
		contract.ErrVersionMismatch,
	}
	for _, want := range sentinels {
		code := contract.CodeOf(want)
		if code == contract.CodeUnknown {
			t.Fatalf("sentinel %v has no registered code", want)
		}
		if got := contract.FromCode(code); !errors.Is(got, want) {
			t.Fatalf("code %q round-trip failed: want %v got %v", code, want, got)
		}
	}
	if code := contract.CodeOf(nil); code != "" {
		t.Fatalf("nil error must map to empty code, got %q", code)
	}
	if code := contract.CodeOf(errors.New("boom")); code != contract.CodeUnknown {
		t.Fatalf("unregistered error must map to CodeUnknown, got %q", code)
	}
	if err := contract.FromCode("never_registered"); !errors.Is(err, contract.ErrUnknownCode) {
		t.Fatalf("expected ErrUnknownCode, got %v", err)
	}
}

func TestRegisteredCodesUnique(t *testing.T) {
	seen := make(map[contract.ErrorCode]int)
	for _, code := range contract.RegisteredCodes() {
		seen[code]++
		if seen[code] > 1 {
			t.Fatalf("duplicate error code %q", code)
		}
	}
}

func TestPermissionKnown(t *testing.T) {
	for _, p := range []string{contract.PermIdentityRead, contract.PermMeteringRead, contract.PermAuditWrite} {
		if !contract.PermissionKnown(p) {
			t.Fatalf("frozen permission %q not known", p)
		}
	}
	if contract.PermissionKnown("token.transfer") {
		t.Fatal("token.transfer must never be a known permission")
	}
}

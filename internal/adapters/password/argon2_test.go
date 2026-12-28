package password

import (
	"strings"
	"testing"
)

func TestArgon2idHashAndVerify(t *testing.T) {
	hasher := New(Params{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	hash, err := hasher.Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=64,t=1,p=1$") || strings.Contains(hash, "correct") {
		t.Fatalf("hash = %q", hash)
	}
	other, _ := hasher.Hash("correct horse battery staple")
	if other == hash {
		t.Fatal("hashes of the same password must use distinct salts")
	}
	if ok, err := hasher.Verify(hash, "correct horse battery staple"); !ok || err != nil {
		t.Fatalf("verify = %v, %v", ok, err)
	}
	if ok, err := hasher.Verify(hash, "correct horse battery stapler"); ok || err != nil {
		t.Fatalf("wrong password verified: %v, %v", ok, err)
	}
	// Hashes keep verifying after the default parameters change.
	if ok, _ := New(DefaultParams).Verify(hash, "correct horse battery staple"); !ok {
		t.Fatal("verification must use the hash's own parameters")
	}
}

func TestArgon2idRejectsMalformedAndAbusiveHashes(t *testing.T) {
	hasher := New(DefaultParams)
	for _, hash := range []string{"", "plain", "$argon2i$v=19$m=64,t=1,p=1$c2FsdA$a2V5", "$argon2id$v=19$m=99999999,t=1,p=1$c2FsdA$a2V5",
		"$argon2id$v=19$m=64,t=1000,p=1$c2FsdA$a2V5", "$argon2id$v=19$m=64,t=1,p=1$!!$a2V5"} {
		if ok, err := hasher.Verify(hash, "x"); ok || err == nil {
			t.Errorf("Verify(%q) = %v, %v", hash, ok, err)
		}
	}
}

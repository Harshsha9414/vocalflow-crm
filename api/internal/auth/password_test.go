package auth

import "testing"

func TestHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if hash == "" {
		t.Fatal("empty hash")
	}

	ok, err := VerifyPassword("correct horse battery staple", hash)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !ok {
		t.Fatal("expected password to verify")
	}

	ok, err = VerifyPassword("wrong password", hash)
	if err != nil {
		t.Fatalf("verify wrong: %v", err)
	}
	if ok {
		t.Fatal("wrong password verified")
	}
}

func TestHashIsSalted(t *testing.T) {
	a, _ := HashPassword("same-password")
	b, _ := HashPassword("same-password")
	if a == b {
		t.Fatal("two hashes of the same password are identical; salt is not being used")
	}
}

func TestVerifyRejectsMalformedHash(t *testing.T) {
	cases := []string{"", "plaintext", "$argon2id$v=19$m=1", "$2a$10$abcdefghijklmnopqrstuv"}
	for _, c := range cases {
		if ok, err := VerifyPassword("x", c); err == nil || ok {
			t.Fatalf("expected error for %q, got ok=%v err=%v", c, ok, err)
		}
	}
}

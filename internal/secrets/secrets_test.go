package secrets

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func newService(t *testing.T, b byte) *Service {
	t.Helper()
	s, err := New(testKey(b))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const purpose = "custom_certificates.private_key"

func TestRoundTrip(t *testing.T) {
	s := newService(t, 1)
	for _, pt := range [][]byte{[]byte("-----BEGIN PRIVATE KEY-----\nabc\n"), []byte("x"), {}} {
		ct, err := s.Encrypt(purpose, pt)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(ct, "v1:") {
			t.Fatalf("missing version prefix: %q", ct)
		}
		got, err := s.Decrypt(purpose, ct)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, pt) {
			t.Fatalf("got %q want %q", got, pt)
		}
	}
}

func TestSamePlaintextEncryptsDifferently(t *testing.T) {
	s := newService(t, 1)
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		ct, err := s.Encrypt(purpose, []byte("same"))
		if err != nil {
			t.Fatal(err)
		}
		if seen[ct] {
			t.Fatal("ciphertext repeated: nonce reused")
		}
		seen[ct] = true
	}
}

func TestNewRejectsWrongKeySize(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Fatalf("size %d accepted", n)
		}
	}
}

func TestWrongKeyFails(t *testing.T) {
	ct, _ := newService(t, 1).Encrypt(purpose, []byte("secret"))
	_, err := newService(t, 2).Decrypt(purpose, ct)
	if !errors.Is(err, ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestWrongPurposeFails(t *testing.T) {
	s := newService(t, 1)
	ct, _ := s.Encrypt("custom_certificates.private_key", []byte("secret"))
	_, err := s.Decrypt("settings.dns_credentials", ct)
	if !errors.Is(err, ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestTamperedCiphertextFails(t *testing.T) {
	s := newService(t, 1)
	ct, _ := s.Encrypt(purpose, []byte("a reasonably long secret value"))
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ct, "v1:"))
	if err != nil {
		t.Fatal(err)
	}
	// Flip one bit in the nonce, in the body, and in the tag (last byte).
	for _, idx := range []int{0, nonceSize, len(raw) - 1} {
		mod := bytes.Clone(raw)
		mod[idx] ^= 1
		_, err := s.Decrypt(purpose, "v1:"+base64.RawURLEncoding.EncodeToString(mod))
		if !errors.Is(err, ErrAuthentication) {
			t.Fatalf("flip at %d: got %v", idx, err)
		}
	}
}

func TestMalformedInputsAreDistinct(t *testing.T) {
	s := newService(t, 1)
	short := "v1:" + base64.RawURLEncoding.EncodeToString(make([]byte, nonceSize+tagSize-1))
	cases := []struct {
		name, in string
		want     error
	}{
		{"empty", "", ErrMalformed},
		{"prefix only", "v1:", ErrMalformed},
		{"no separator", "garbage", ErrMalformed},
		{"bad base64", "v1:!!!not-base64!!!", ErrMalformed},
		{"too short", short, ErrMalformed},
		{"unknown version", "v2:AAAA", ErrUnknownVersion},
		{"empty version", ":AAAA", ErrUnknownVersion},
	}
	for _, c := range cases {
		_, err := s.Decrypt(purpose, c.in)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v want %v", c.name, err, c.want)
		}
		for _, other := range []error{ErrMalformed, ErrUnknownVersion, ErrAuthentication} {
			if other != c.want && errors.Is(err, other) {
				t.Errorf("%s: error also matches %v", c.name, other)
			}
		}
	}
}

func TestEmptyPurposeRejected(t *testing.T) {
	s := newService(t, 1)
	if _, err := s.Encrypt("", []byte("x")); err == nil {
		t.Fatal("empty purpose accepted by Encrypt")
	}
	ct, _ := s.Encrypt(purpose, []byte("x"))
	if _, err := s.Decrypt("", ct); err == nil {
		t.Fatal("empty purpose accepted by Decrypt")
	}
}

// Compile-time check that the service satisfies the interface stores depend on.
var _ Cipher = (*Service)(nil)

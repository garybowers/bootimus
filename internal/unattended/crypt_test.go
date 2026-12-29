package unattended

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSHA512CryptMatchesOpenSSL(t *testing.T) {
	for _, tc := range []struct{ password, salt, want string }{
		{"Hello world!", "saltstring", "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"a longer passphrase with £ and more than sixty-four bytes in total, honestly it is", "abcDEF./12345678", "$6$abcDEF./12345678$B57iY2Zni0lmil4is/VPX6qOHOZL4RTMk4guKiB8yZ.0axFmaeIRNMqV8wJQZbNpO1jC8vbZZQL2IhTDi4Vcx0"},
	} {
		if got := sha512Crypt([]byte(tc.password), []byte(tc.salt)); got != tc.want {
			t.Errorf("sha512Crypt(%q) = %s, want %s", tc.password, got, tc.want)
		}
	}
}

func TestHashPasswordUsesAFreshSalt(t *testing.T) {
	first, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasPrefix(first, "$6$") || strings.Contains(first, "correct") {
		t.Fatalf("hashes = %q and %q", first, second)
	}
	salt := strings.Split(first, "$")[2]
	if got := sha512Crypt([]byte("correct horse"), []byte(salt)); got != first {
		t.Fatalf("hash does not verify: %s", got)
	}
}

func TestVaultSealsAndOpens(t *testing.T) {
	dir := t.TempDir()
	vault := NewVault(dir)
	sealed, err := vault.Seal("Pa$$w0rd £")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "Pa$$") {
		t.Fatalf("sealed value shows the secret: %s", sealed)
	}
	info, err := os.Stat(filepath.Join(dir, KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode = %v", info.Mode())
	}
	if got, err := NewVault(dir).Open(sealed); err != nil || got != "Pa$$w0rd £" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if _, err := NewVault(t.TempDir()).Open(sealed); err != ErrUnreadableSecret {
		t.Fatalf("another server opened the secret: %v", err)
	}
}

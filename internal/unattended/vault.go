package unattended

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

const (
	KeyFile   = "secrets.key"
	keyLength = 32
)

var ErrUnreadableSecret = errors.New("a saved password or product key cannot be read on this server; enter it again in the profile")

type Vault struct {
	path string
	mu   sync.Mutex
}

func NewVault(dataDir string) *Vault {
	return &Vault{path: filepath.Join(dataDir, KeyFile)}
}

func (v *Vault) Seal(secret string) (string, error) {
	if secret == "" {
		return "", nil
	}
	key, err := v.key(true)
	if err != nil {
		return "", err
	}
	aead, err := newAEAD(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(secret), nil)), nil
}

func (v *Vault) Open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	key, err := v.key(false)
	if err != nil {
		return "", ErrUnreadableSecret
	}
	aead, err := newAEAD(key)
	if err != nil {
		return "", ErrUnreadableSecret
	}
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(data) < aead.NonceSize() {
		return "", ErrUnreadableSecret
	}
	secret, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], nil)
	if err != nil {
		return "", ErrUnreadableSecret
	}
	return string(secret), nil
}

func (v *Vault) key(create bool) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	key, err := os.ReadFile(v.path)
	if err == nil {
		if len(key) != keyLength {
			return nil, fmt.Errorf("%s is damaged", v.path)
		}
		return key, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || !create {
		return nil, fmt.Errorf("read the key that protects saved passwords: %w", err)
	}
	key = make([]byte, keyLength)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(v.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create the key that protects saved passwords: %w", err)
	}
	_, err = file.Write(key)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(v.path)
		return nil, fmt.Errorf("save the key that protects saved passwords: %w", err)
	}
	return key, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

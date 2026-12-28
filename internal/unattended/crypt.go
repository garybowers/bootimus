package unattended

import (
	"crypto/rand"
	"crypto/sha512"
	"strings"
)

const (
	cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	cryptRounds   = 5000
	cryptPrefix   = "$6$"
	saltLength    = 16
)

var cryptOrder = [21][3]int{
	{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4}, {47, 5, 26}, {6, 27, 48},
	{28, 49, 7}, {50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32}, {12, 33, 54}, {34, 55, 13},
	{56, 14, 35}, {15, 36, 57}, {37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19}, {62, 20, 41},
}

func HashPassword(password string) (string, error) {
	random := make([]byte, saltLength)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	salt := make([]byte, saltLength)
	for i, b := range random {
		salt[i] = cryptAlphabet[b&63]
	}
	return sha512Crypt([]byte(password), salt), nil
}

func sha512Crypt(password, salt []byte) string {
	alternate := sha512.New()
	alternate.Write(password)
	alternate.Write(salt)
	alternate.Write(password)
	alternateSum := alternate.Sum(nil)

	first := sha512.New()
	first.Write(password)
	first.Write(salt)
	first.Write(repeatTo(alternateSum, len(password)))
	for n := len(password); n > 0; n >>= 1 {
		if n&1 != 0 {
			first.Write(alternateSum)
		} else {
			first.Write(password)
		}
	}
	sum := first.Sum(nil)

	passwordDigest := sha512.New()
	for range len(password) {
		passwordDigest.Write(password)
	}
	passwordBytes := repeatTo(passwordDigest.Sum(nil), len(password))

	saltDigest := sha512.New()
	for range 16 + int(sum[0]) {
		saltDigest.Write(salt)
	}
	saltBytes := repeatTo(saltDigest.Sum(nil), len(salt))

	for round := range cryptRounds {
		digest := sha512.New()
		if round&1 != 0 {
			digest.Write(passwordBytes)
		} else {
			digest.Write(sum)
		}
		if round%3 != 0 {
			digest.Write(saltBytes)
		}
		if round%7 != 0 {
			digest.Write(passwordBytes)
		}
		if round&1 != 0 {
			digest.Write(sum)
		} else {
			digest.Write(passwordBytes)
		}
		sum = digest.Sum(nil)
	}

	var out strings.Builder
	out.WriteString(cryptPrefix)
	out.Write(salt)
	out.WriteByte('$')
	for _, group := range cryptOrder {
		encode24(&out, sum[group[0]], sum[group[1]], sum[group[2]], 4)
	}
	encode24(&out, 0, 0, sum[63], 2)
	return out.String()
}

func repeatTo(block []byte, length int) []byte {
	out := make([]byte, 0, length+len(block))
	for len(out) < length {
		out = append(out, block...)
	}
	return out[:length]
}

func encode24(out *strings.Builder, high, middle, low byte, characters int) {
	value := uint(high)<<16 | uint(middle)<<8 | uint(low)
	for range characters {
		out.WriteByte(cryptAlphabet[value&63])
		value >>= 6
	}
}

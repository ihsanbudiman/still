package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Fixed PHC parameters. Reject unknown encodings rather than letting the
// database choose arbitrary memory or time costs.
const passwordPrefix = "$argon2id$v=19$m=65536,t=3,p=2$"

func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
}

func HashPassword(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	b64 := base64.RawStdEncoding
	return passwordPrefix + b64.EncodeToString(salt[:]) + "$" + b64.EncodeToString(derive(password, salt[:]))
}

func verifyPassword(encoded, password string) bool {
	rest, valid := strings.CutPrefix(encoded, passwordPrefix)
	s, h, sep := strings.Cut(rest, "$")
	salt, err1 := base64.RawStdEncoding.Strict().DecodeString(s)
	expected, err2 := base64.RawStdEncoding.Strict().DecodeString(h)
	valid = valid && sep && err1 == nil && err2 == nil && len(salt) == 16 && len(expected) == 32
	if !valid {
		// Missing/inactive accounts must also pay the full verification cost.
		salt, expected = make([]byte, 16), make([]byte, 32)
	}
	return subtle.ConstantTimeCompare(derive(password, salt), expected) == 1 && valid
}

// Package password hashes passwords with Argon2id in the PHC string format.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"

	"runfoundry/internal/domain/ports"
)

// Params are Argon2id cost parameters. Memory is in KiB.
type Params struct {
	Memory      uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  int
	KeyLength   uint32
}

// DefaultParams follow the OWASP Argon2id recommendation (19 MiB, 2
// passes, 1 lane). Benchmark them on the deployment's hardware before
// raising.
var DefaultParams = Params{Memory: 19 * 1024, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32}

// Argon2id implements ports.PasswordHasher. Hashing is bounded to
// GOMAXPROCS concurrent computations so a burst of sign-ins cannot
// exhaust memory.
type Argon2id struct {
	params Params
	slots  chan struct{}
}

var _ ports.PasswordHasher = (*Argon2id)(nil)

// New returns a hasher with params.
func New(params Params) *Argon2id {
	return &Argon2id{params: params, slots: make(chan struct{}, max(1, runtime.GOMAXPROCS(0)))}
}

var errMalformed = errors.New("malformed password hash")

// Hash implements ports.PasswordHasher.
func (a *Argon2id) Hash(password string) (string, error) {
	salt := make([]byte, a.params.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	a.slots <- struct{}{}
	key := argon2.IDKey([]byte(password), salt, a.params.Iterations, a.params.Memory, a.params.Parallelism, a.params.KeyLength)
	<-a.slots
	encode := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, a.params.Memory, a.params.Iterations,
		a.params.Parallelism, encode(salt), encode(key)), nil
}

// Verify implements ports.PasswordHasher. Parameters come from the hash,
// so hashes made with older parameters keep verifying.
func (a *Argon2id) Verify(hash, password string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errMalformed
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errMalformed
	}
	var p Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Iterations, &p.Parallelism); err != nil {
		return false, errMalformed
	}
	if p.Memory == 0 || p.Memory > 1<<21 || p.Iterations == 0 || p.Iterations > 64 || p.Parallelism == 0 {
		return false, errMalformed // refuse hashes that would exhaust the server
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, errMalformed
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) == 0 || len(key) > 128 {
		return false, errMalformed
	}
	a.slots <- struct{}{}
	computed := argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, uint32(len(key)))
	<-a.slots
	return subtle.ConstantTimeCompare(key, computed) == 1, nil
}

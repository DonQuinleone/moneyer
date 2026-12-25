// Package auth checks passwords and single sign-on, and seals what must not be stored in the clear.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	// MinPassword is the shortest password accepted, in characters.
	MinPassword = 12
)

var b64 = base64.RawStdEncoding

// hashing limits how many passwords are checked at once, since each takes 19 MB.
var hashing = make(chan struct{}, 4)

func key(password string, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, t, m, p, n)
}

func CheckPassword(p string) error {
	if utf8.RuneCountInString(p) < MinPassword {
		return fmt.Errorf("use at least %d characters", MinPassword)
	}
	if len(p) > 1024 {
		return errors.New("that password is too long")
	}
	return nil
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key(password, salt, argonTime, argonMemory, argonThreads, 32)))
}

var decoy = sync.OnceValue(func() string { return HashPassword(rand.Text()) })

// VerifyPassword takes as long for a person who has no password as for one who does.
func VerifyPassword(hash, password string) bool {
	known := hash != ""
	if !known {
		hash = decoy()
	}
	part := strings.Split(hash, "$")
	if len(part) != 6 || part[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(part[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err1 := b64.DecodeString(part[4])
	want, err2 := b64.DecodeString(part[5])
	if err1 != nil || err2 != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key(password, salt, t, m, p, uint32(len(want))), want) == 1 && known
}

// Limiter slows down guessing. It counts attempts by key over a sliding window.
type Limiter struct {
	Max    int
	Window time.Duration
	mu     sync.Mutex
	fails  map[string][]time.Time
}

func (l *Limiter) recent(k string) []time.Time {
	list := l.fails[k]
	for len(list) > 0 && time.Since(list[0]) > l.Window {
		list = list[1:]
	}
	return list
}

// Try counts an attempt before it is made, so that many at once cannot all slip through.
func (l *Limiter) Try(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.fails) > 10000 {
		maps.DeleteFunc(l.fails, func(k string, _ []time.Time) bool { return len(l.recent(k)) == 0 })
	}
	if l.fails == nil || len(l.fails) > 50000 {
		l.fails = map[string][]time.Time{}
	}
	list := l.recent(key)
	if len(list) >= l.Max {
		return false
	}
	l.fails[key] = append(list, time.Now())
	return true
}

// Undo takes back the last attempt, which turned out not to be a guess.
func (l *Limiter) Undo(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.fails[key]); n > 0 {
		l.fails[key] = l.fails[key][:n-1]
	}
}

func (l *Limiter) Clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// Box seals API keys and sign-in state with a key kept outside the database.
type Box struct{ aead cipher.AEAD }

// OpenBox reads the key file in the data directory, or makes one the first time.
func OpenBox(data string) (*Box, error) {
	path := filepath.Join(data, "secret.key")
	k, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		k = make([]byte, 32)
		rand.Read(k)
		if err = os.MkdirAll(data, 0o700); err == nil {
			err = os.WriteFile(path, k, 0o600)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(k) != 32 {
		return nil, fmt.Errorf("%s is damaged: it must hold 32 bytes", path)
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &Box{aead}, err
}

// Seal encrypts a value for one purpose; it cannot be opened for another.
func (b *Box) Seal(purpose, value string) string {
	return base64.RawURLEncoding.EncodeToString(b.aead.Seal(nil, nil, []byte(value), []byte(purpose)))
}

func (b *Box) Open(purpose, sealed string) (string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return "", false
	}
	v, err := b.aead.Open(nil, nil, raw, []byte(purpose))
	return string(v), err == nil
}

// NewCode is a random code to put in an address.
func NewCode() string { return rand.Text() }

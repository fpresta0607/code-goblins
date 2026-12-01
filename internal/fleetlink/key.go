// Package fleetlink lets another Code Goblins home of the owner's work for
// this board over his tailnet. A one-use link pairs it, each home signs what
// it sends with a key of its own that never leaves it, and the home that
// works always calls the board, never the other way, so it opens nothing.
package fleetlink

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// keyFile holds this home's device key. The homes paired with it know only
// its public half.
const keyFile = "device-key"

// deviceKey is this home's device key, made the first time one is needed.
func deviceKey(dir string) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, keyFile)
	data, err := fsx.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data, err = newKey(path)
	}
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("this home's device key cannot be read; remove " + path + " and pair this machine again")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// newKey writes a new key where no process has written one yet: a hard link
// takes the key's name only while no file has it, so two commands of this
// home making one at the same moment both keep the one that landed first.
func newKey(path string) ([]byte, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	temp := path + "." + hex.EncodeToString(seed[:4]) + ".new"
	if err := auth.WriteSecretFile(temp, base64.StdEncoding.EncodeToString(seed)); err != nil {
		return nil, err
	}
	defer os.Remove(temp)
	if err := os.Link(temp, path); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return fsx.ReadFile(path)
}

// fingerprint names a public key in a link.
func fingerprint(public ed25519.PublicKey) string {
	sum := sha256.Sum256(public)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// sign signs the parts of what a home sends, one per line, the last of
// which hashes its body, so a signature holds for that one call alone.
func sign(key ed25519.PrivateKey, parts ...string) string {
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(strings.Join(parts, "\n"))))
}

// signedBy reports whether signature is public's over parts.
func signedBy(public []byte, signature string, parts ...string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(signature)
	return err == nil && len(public) == ed25519.PublicKeySize && ed25519.Verify(public, []byte(strings.Join(parts, "\n")), raw)
}

func bodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

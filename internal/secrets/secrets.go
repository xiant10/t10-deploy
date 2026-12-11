// Package secrets holds the secrets t10 makes for itself: the fixed development
// values in local mode, and in production ones generated once into a state
// directory and kept, so the data they sign and encrypt stays readable.
package secrets

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Spec is how to make one secret.
type Spec struct {
	Shape string
	Dev   string
	Size  int
}

// Store holds a deployment's secrets.
type Store struct {
	Dir    string // the state directory; empty in local mode
	Values map[string]string
	local  bool
	dirty  bool
}

// Local returns a store that answers each secret with its development value.
func Local() *Store { return &Store{Values: map[string]string{}, local: true} }

// Open reads <dir>/secrets.json, or starts an empty one. rotate discards what was there.
func Open(dir string, rotate bool) (*Store, error) {
	s := &Store{Dir: dir, Values: map[string]string{}}
	if rotate {
		s.dirty = true
		return s, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.Values); err != nil {
		return nil, fmt.Errorf("%s/secrets.json: %w", dir, err)
	}
	return s, nil
}

// Get returns a secret, making it when the store doesn't have it yet.
func (s *Store) Get(name string, spec Spec) (string, error) {
	if s.local {
		if spec.Dev == "" {
			return "", fmt.Errorf("secret %s has no development value", name)
		}
		return spec.Dev, nil
	}
	if v, ok := s.Values[name]; ok {
		return v, nil
	}
	v, err := Make(spec)
	if err != nil {
		return "", fmt.Errorf("secret %s: %w", name, err)
	}
	s.Values[name] = v
	s.dirty = true
	return v, nil
}

// Local says whether this store hands out development values.
func (s *Store) IsLocal() bool { return s.local }

// Save writes secrets.json when something changed: the directory 0700, the file 0600.
func (s *Store) Save() error {
	if s.local || !s.dirty {
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.Values, "", "  ")
	if err != nil {
		return err
	}
	if err := WriteFile(filepath.Join(s.Dir, "secrets.json"), append(data, '\n')); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

// WriteFile writes a file only its owner can read.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Make generates a secret of a shape, as gen.py and authctl make them.
func Make(spec Spec) (string, error) {
	size := spec.Size
	switch spec.Shape {
	case "hex", "":
		if size == 0 {
			size = 24
		}
		return hex.EncodeToString(randBytes(size)), nil
	case "base64":
		if size == 0 {
			size = 32
		}
		return base64.StdEncoding.EncodeToString(randBytes(size)), nil
	case "totp": // authctl gen-totp-key
		return base64.StdEncoding.EncodeToString(randBytes(32)), nil
	case "signing-key": // authctl gen-key: P-256, SEC 1 PEM
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return "", err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return "", err
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})), nil
	case "token":
		if size == 0 {
			size = 36
		}
		return base64.RawURLEncoding.EncodeToString(randBytes(size)), nil
	case "password":
		if size == 0 {
			size = 12
		}
		return hex.EncodeToString(randBytes(size)), nil
	case "livekit-key":
		return "t10" + hex.EncodeToString(randBytes(4)), nil
	case "livekit-secret": // 40 characters, letters and digits: LiveKit's config takes it unquoted
		s := base64.RawURLEncoding.EncodeToString(randBytes(30))
		return strings.NewReplacer("-", "x", "_", "y").Replace(s), nil
	}
	return "", fmt.Errorf("unknown shape %q", spec.Shape)
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails; see crypto/rand
	return b
}

// Names lists the store's secrets, sorted.
func (s *Store) Names() []string {
	out := make([]string, 0, len(s.Values))
	for k := range s.Values {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

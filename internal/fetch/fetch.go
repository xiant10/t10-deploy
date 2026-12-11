// Package fetch gets a file by URL and sha256, and keeps it in a cache keyed by
// that digest. Releases, manifests bundles and module files all come through
// it, so each is checked the same way and none is used unless it matches.
package fetch

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrOffline is returned when a file isn't cached and the network can't be reached.
var ErrOffline = errors.New("offline")

// Cache is a folder of files named by their sha256.
type Cache struct {
	Dir    string
	Client *http.Client // nil: a client with a 30 second timeout
}

// Sum is the lowercase hex sha256 of data.
func Sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func (c *Cache) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Cache) blob(digest string) string { return filepath.Join(c.Dir, "blobs", digest) }

// Cached returns the file with this digest if it is in the cache and still has it.
func (c *Cache) Cached(digest string) ([]byte, bool) {
	data, err := os.ReadFile(c.blob(digest))
	if err != nil || Sum(data) != digest {
		return nil, false
	}
	return data, true
}

// Get returns the file at url, which must have this sha256. A cached copy is
// used without the network. A file that doesn't match is an error and is kept
// nowhere. When the network can't be reached the error wraps ErrOffline.
func (c *Cache) Get(url, digest string) ([]byte, bool, error) {
	digest = strings.ToLower(strings.TrimSpace(digest))
	if len(digest) != 64 {
		return nil, false, fmt.Errorf("%s: %q is not a sha256 digest", url, digest)
	}
	if data, ok := c.Cached(digest); ok {
		return data, true, nil
	}
	data, err := c.Download(url)
	if err != nil {
		return nil, false, err
	}
	if got := Sum(data); got != digest {
		return nil, false, fmt.Errorf("%s: sha256 is %s, want %s; not used", url, got, digest)
	}
	if err := c.put(digest, data); err != nil {
		return nil, false, err
	}
	return data, false, nil
}

// Download fetches url with no digest check, for the small files that name a digest.
func (c *Cache) Download(url string) ([]byte, error) {
	resp, err := c.client().Get(url)
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %v", url, ErrOffline, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func (c *Cache) put(digest string, data []byte) error {
	path := c.blob(digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".part-")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	return os.Rename(tmp.Name(), path)
}

// Name records which digest a name (such as a release) last resolved to, so a
// later run can find the file with no network.
func (c *Cache) Name(kind, name, digest string) error {
	path := filepath.Join(c.Dir, kind, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(digest+"\n"), 0o600)
}

// Named returns the digest recorded for a name, or "".
func (c *Cache) Named(kind, name string) string {
	b, err := os.ReadFile(filepath.Join(c.Dir, kind, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// DigestFile reads the digest from a .sha256 file's text: "<hex>" or "<hex>  <name>".
func DigestFile(text []byte) (string, error) {
	f := strings.Fields(string(text))
	if len(f) == 0 || len(f[0]) != 64 {
		return "", fmt.Errorf("not a sha256 file")
	}
	return strings.ToLower(f[0]), nil
}

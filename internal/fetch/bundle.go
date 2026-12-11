package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Bundle returns the folder a tar.gz at url (with this sha256) is unpacked
// into, fetching and unpacking it once. The folder is named by the digest, so a
// different bundle never reuses it, and it's written whole or not at all.
func (c *Cache) Bundle(url, digest string) (dir string, err error) {
	digest = strings.ToLower(digest)
	dir = filepath.Join(c.Dir, "bundles", digest)
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return dir, nil
	}
	data, _, err := c.Get(url, digest)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Join(c.Dir), ".unpack-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := untar(data, tmp); err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		if st, e2 := os.Stat(dir); e2 == nil && st.IsDir() { // another run got there first
			return dir, nil
		}
		return "", err
	}
	return dir, nil
}

// untar unpacks regular files and directories, refusing any path that leaves dir.
func untar(data []byte, dir string) error {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if name == "." {
			continue
		}
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("entry %q leaves the folder", h.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("entry %q: only files and folders are allowed", h.Name)
		}
	}
}

// Package release reads pin sets: every image a deployment runs, by an
// immutable reference.
package release

import (
	"bytes"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Release is one pin set.
type Release struct {
	Name   string            `yaml:"release"`
	Images map[string]string `yaml:"images"`
}

var (
	digestRe = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	shaTagRe = regexp.MustCompile(`:sha-[0-9a-f]{7,40}$`)
)

// Load reads releases/<name>.yaml and checks every pin.
func Load(dir fs.FS, name string) (*Release, error) {
	data, err := fs.ReadFile(dir, name+".yaml")
	if err != nil {
		return nil, fmt.Errorf("release %s: no such release (have %s)", name, strings.Join(List(dir), ", "))
	}
	return Parse(data, name)
}

// Parse reads one release file and checks it.
func Parse(data []byte, name string) (*Release, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var r Release
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("release %s: %w", name, err)
	}
	if r.Name != name {
		return nil, fmt.Errorf("release %s: the file says release %q", name, r.Name)
	}
	return &r, r.Check()
}

// Check refuses any image not pinned by a sha- tag or a digest.
func (r *Release) Check() error {
	var bad []string
	for name, ref := range r.Images {
		if !Immutable(ref) {
			bad = append(bad, fmt.Sprintf("%s (%s)", name, ref))
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		return fmt.Errorf("release %s: pin these by a sha- tag or a digest: %s", r.Name, strings.Join(bad, ", "))
	}
	return nil
}

// Immutable says whether an image reference can't move.
func Immutable(ref string) bool { return digestRe.MatchString(ref) || shaTagRe.MatchString(ref) }

// Image returns the pinned reference for an image name.
func (r *Release) Image(name string) (string, bool) {
	ref, ok := r.Images[name]
	return ref, ok
}

// List names the releases there are, newest last.
func List(dir fs.FS) []string {
	entries, _ := fs.ReadDir(dir, ".")
	var out []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".yaml"); ok {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

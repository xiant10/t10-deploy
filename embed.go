// Package t10deploy carries the module catalog and the releases, built into the
// renderer so a config needs nothing else from this repo.
package t10deploy

import (
	"embed"
	"io/fs"
)

//go:embed modules/*.yaml modules/files releases/*.yaml
var files embed.FS

// Modules is the catalog's module files.
func Modules() fs.FS { s, _ := fs.Sub(files, "modules"); return named{s, "modules"} }

// Releases is the release files.
func Releases() fs.FS { s, _ := fs.Sub(files, "releases"); return s }

type named struct {
	fs.FS
	name string
}

// Name is how the catalog names these files in errors.
func (n named) Name() string { return n.name }

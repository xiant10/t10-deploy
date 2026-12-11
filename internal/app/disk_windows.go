//go:build windows

package app

// freeBytes is unknown on Windows: doctor skips the disk check there.
func freeBytes(string) (uint64, bool) { return 0, false }

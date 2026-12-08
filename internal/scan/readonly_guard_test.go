package scan

import (
	"testing"

	"shelf/internal/readonlycheck"
)

// TestScanPackageHasNoWriteCalls fails if non-test code in this package ever calls a
// file-writing os function. Writes belong in internal/store, never in the scanner.
func TestScanPackageHasNoWriteCalls(t *testing.T) {
	readonlycheck.Forbid(t, ".", readonlycheck.WriteCalls)
}

// TestFSInfoHasNoWriteCalls covers the attribute helpers the scanner relies on.
func TestFSInfoHasNoWriteCalls(t *testing.T) {
	readonlycheck.Forbid(t, "../fsinfo", readonlycheck.WriteCalls)
}

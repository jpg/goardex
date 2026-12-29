// SPDX-License-Identifier: Apache-2.0

//go:build darwin || linux

package live

import (
	"os"
	"testing"
)

// The null device takes data like a file, but nothing can make it safe on disk. That is
// how a test can see that the package asks for it.
func TestSafeOnDisk(t *testing.T) {
	d, err := openDisk(t.TempDir())
	must(t, err)
	defer d.Close()
	must(t, d.write("file", []byte("data")), d.sync())
	devices, err := openDisk("/dev")
	must(t, err)
	defer devices.Close()
	if err := devices.write("null", []byte("data")); err == nil {
		t.Error("a file's contents are not made safe")
	}
	if err := syncFolder(func(string) (*os.File, error) { return devices.Open("null") }, "."); err == nil {
		t.Error("a folder's names are not made safe")
	}
}

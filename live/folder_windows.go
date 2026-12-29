// SPDX-License-Identifier: Apache-2.0

package live

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// lock opens a file that nobody else can open until it is closed, or the program ends.
// Until then Windows does not let anybody give the folder another name.
func lock(d disk) (io.Closer, error) {
	path := filepath.Join(d.Name(), lockName)
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const alone, sharingViolation = 0, syscall.Errno(32)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, alone, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, sharingViolation) {
		return nil, ErrLocked
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// syncFolder does nothing, because Windows cannot sync a folder. NTFS keeps a journal of
// names, in their order, so a power cut can only undo the last of them.
func syncFolder(func(name string) (*os.File, error), string) error { return nil }

// SPDX-License-Identifier: Apache-2.0

//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package live

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// lock takes a lock that ends when it is closed, or when the program does.
func lock(d disk) (io.Closer, error) {
	f, err := d.OpenFile(lockName, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrLocked
		}
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// syncFolder makes the names in a folder safe.
func syncFolder(open func(name string) (*os.File, error), dir string) error {
	f, err := open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

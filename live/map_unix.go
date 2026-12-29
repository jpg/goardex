// SPDX-License-Identifier: Apache-2.0

//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package live

import (
	"fmt"
	"math"
	"syscall"

	"github.com/jpg/goardex"
)

func (m mapping) mapFile(name string) (*contents, error) {
	f, err := m.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close() // which leaves it mapped
	info, err := f.Stat()
	var data []byte
	if err == nil {
		size := info.Size()
		if size == 0 {
			return nil, fmt.Errorf("%s: %w", name, goardex.ErrFormat)
		}
		// A 32-bit machine has no room for a larger file, and its system says so.
		data, err = syscall.Mmap(int(f.Fd()), 0, int(min(size, math.MaxInt)), syscall.PROT_READ, syscall.MAP_SHARED)
	}
	if err != nil {
		return nil, fmt.Errorf("goardex: cannot map %s: %w", name, err)
	}
	return newContents(data, func() error { return syscall.Munmap(data) }), nil
}

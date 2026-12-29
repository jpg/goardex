// SPDX-License-Identifier: Apache-2.0

//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || windows)

package live

import (
	"errors"
	"io"
	"os"
)

// lock fails, because two writers would spoil a folder and nothing here stops them.
func lock(disk) (io.Closer, error) { return nil, errors.ErrUnsupported }

func syncFolder(func(name string) (*os.File, error), string) error { return nil }

// SPDX-License-Identifier: Apache-2.0

package live

import (
	"errors"
	"os"
	"path/filepath"
)

// folder is what the package needs of a file system. Tests have one that stops, and
// forgets what was not safe yet.
type folder interface {
	names() ([]string, error)
	read(name string) ([]byte, error)
	// write makes a file whose contents are safe on disk when it returns. Its name is
	// safe only after sync.
	write(name string, data []byte) error
	rename(from, to string) error
	remove(name string) error
	// sync makes every change of names safe.
	sync() error
}

// disk is a real folder. It stays the same one if somebody gives the folder another name,
// or if the program changes its working directory.
type disk struct{ *os.Root }

func openDisk(dir string) (disk, error) {
	root, err := os.OpenRoot(dir)
	return disk{root}, err
}

// makeFolder makes a folder and those above it, where they are missing. Their names are
// safe when it returns.
func makeFolder(dir string) error {
	above := []string{filepath.Dir(filepath.Clean(dir))}
	for at := above[0]; at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Stat(at); err == nil {
			break
		}
		above = append(above, filepath.Dir(at))
	}
	err := os.MkdirAll(dir, 0o777)
	for _, d := range above {
		if err == nil {
			err = syncFolder(os.Open, d)
		}
	}
	return err
}

func (d disk) names() ([]string, error) {
	f, err := d.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// ReadDir would look at each file, and leave out one that a Writer removes meanwhile.
	// Then the newest generation could be missing.
	return f.Readdirnames(-1)
}

func (d disk) read(name string) ([]byte, error) { return d.ReadFile(name) }

func (d disk) write(name string, data []byte) error {
	f, err := d.Create(name)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func (d disk) rename(from, to string) error { return d.Rename(from, to) }

func (d disk) remove(name string) error { return d.Remove(name) }

func (d disk) sync() error { return syncFolder(d.Open, ".") }

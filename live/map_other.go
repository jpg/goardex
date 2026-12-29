// SPDX-License-Identifier: Apache-2.0

//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package live

func (m mapping) mapFile(name string) (*contents, error) {
	data, err := m.read(name)
	return newContents(data, nil), err
}

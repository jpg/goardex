// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
)

// ReadJSON refuses names that v does not have. A misspelt one would leave something
// out.
func ReadJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("something follows the JSON")
	}
	if string(bytes.TrimSpace(data)) == "null" { // which Decode takes for nothing
		return errors.New("the JSON is null")
	}
	return nil
}

func WriteJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

// Save writes a file of its own beside the one at path and then renames it, so that nobody
// reads half an index, and if ctx ends the old one stays. Who could read that can read the
// new one too, and nobody else. It returns the size.
func Save(ctx context.Context, b io.WriterTo, path string) (int, error) {
	mode := os.FileMode(0o666) // less what the user's umask takes off
	old, err := os.Stat(path)
	if err == nil {
		mode = 0o600 // until it is whole
	}
	f, err := os.OpenFile(fmt.Sprintf("%s.%08x.tmp", path, rand.Uint32()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, err
	}
	size, err := b.WriteTo(until{ctx, f})
	if err == nil && old != nil {
		err = os.Chmod(f.Name(), old.Mode().Perm()) // f.Chmod does not work on Windows
	}
	if err == nil {
		err = f.Sync() // or a power cut could leave an empty file with the name
	}
	if err = errors.Join(err, f.Close(), ctx.Err()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return int(size), err
}

// until writes until ctx ends.
type until struct {
	ctx context.Context
	to  io.Writer
}

func (u until) Write(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.to.Write(p)
}

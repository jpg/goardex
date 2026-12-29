// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"io"
	"testing"
)

// Joining files finds a word or a value that a document has twice, without Verify.
func TestMergeTwice(t *testing.T) {
	for want, change := range map[string]func(p *parts){
		`field "tags": the values of document 0 are out of order`: func(p *parts) {
			p.editColumn(t, atTags, func(c *columnParts) { c.values[1] = c.values[0] })
		},
		`field "tags": word 1 is out of order`: func(p *parts) {
			p.edit(wordsSection, atTags, func(b []byte) []byte {
				i := bytes.LastIndexByte(b, 'y')
				b[i] = 'x'
				return b
			})
		},
	} {
		ix, err := Open(rewrite(t, sound(t), change))
		if err != nil {
			t.Fatal(err)
		}
		checkDamage(t, Merge(io.Discard, ix), want)
	}
}

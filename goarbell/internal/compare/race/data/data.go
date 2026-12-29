// SPDX-License-Identifier: Apache-2.0

// Package data is the form of the race's files: a wish or an item on each line, as JSON.
package data

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
)

// Wish is what somebody wants. Its number is that of its line, from 0. Nothing is asked
// about a field that is missing.
type Wish struct {
	City       []string `json:"city,omitempty"` // one of these, and so on
	Brand      []string `json:"brand,omitempty"`
	Contract   []string `json:"contract,omitempty"`
	Seniority  []string `json:"seniority,omitempty"`
	Department []string `json:"department,omitempty"`
	Category   []string `json:"category,omitempty"`
	NotBrand   []string `json:"not_brand,omitempty"` // none of these
	Pay        int64    `json:"pay,omitempty"`       // at least this, or an item that does not say
	Words      []string `json:"words,omitempty"`     // every one of these
}

type Item struct {
	City       string   `json:"city,omitempty"`
	Brand      string   `json:"brand,omitempty"`
	Contract   string   `json:"contract,omitempty"`
	Seniority  string   `json:"seniority,omitempty"`
	Department string   `json:"department,omitempty"`
	Category   []string `json:"category,omitempty"`
	Pay        int64    `json:"pay,omitempty"`  // 0 if the item does not say
	Text       string   `json:"text,omitempty"` // words with a space between them
}

// Each reads a file line by line.
func Each[T any](file string, do func(n int, v T) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	for n := 0; ; n++ {
		var v T
		if err := dec.Decode(&v); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if err := do(n, v); err != nil {
			return err
		}
	}
}

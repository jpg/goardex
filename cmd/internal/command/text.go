// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// Milliseconds rounds to a hundredth.
func Milliseconds(d time.Duration) float64 {
	return math.Round(d.Seconds()*1e5) / 100
}

func DurationText(d time.Duration) string {
	ms := Milliseconds(d)
	switch {
	case ms < 10:
		return fmt.Sprintf("%.2f ms", ms)
	case ms < 1000:
		return fmt.Sprintf("%.0f ms", ms)
	}
	return fmt.Sprintf("%.1f s", ms/1000)
}

// Number puts commas between thousands.
func Number(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s,%03d", Number(n/1000), n%1000)
}

// Count is a number of things, such as "1 page" or "1,200 pages".
func Count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return Number(n) + " " + many
}

func BytesText(n int) string {
	switch {
	case n < 1000:
		return Count(n, "byte", "bytes")
	case n < 1_000_000:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}

// Tame makes what somebody sent safe to print on a terminal, and short.
func Tame(s string) string {
	s = strconv.Quote(s)
	r := []rune(s[1 : len(s)-1])
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return string(r)
}

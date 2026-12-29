// SPDX-License-Identifier: Apache-2.0

package snowball_test

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/arabic"
	"github.com/jpg/goardex/analysis/armenian"
	"github.com/jpg/goardex/analysis/basque"
	"github.com/jpg/goardex/analysis/catalan"
	"github.com/jpg/goardex/analysis/czech"
	"github.com/jpg/goardex/analysis/danish"
	"github.com/jpg/goardex/analysis/dutch"
	"github.com/jpg/goardex/analysis/esperanto"
	"github.com/jpg/goardex/analysis/estonian"
	"github.com/jpg/goardex/analysis/finnish"
	"github.com/jpg/goardex/analysis/greek"
	"github.com/jpg/goardex/analysis/hindi"
	"github.com/jpg/goardex/analysis/hungarian"
	"github.com/jpg/goardex/analysis/indonesian"
	arabicrules "github.com/jpg/goardex/analysis/internal/snowball/arabic"
	armenianrules "github.com/jpg/goardex/analysis/internal/snowball/armenian"
	basquerules "github.com/jpg/goardex/analysis/internal/snowball/basque"
	catalanrules "github.com/jpg/goardex/analysis/internal/snowball/catalan"
	czechrules "github.com/jpg/goardex/analysis/internal/snowball/czech"
	danishrules "github.com/jpg/goardex/analysis/internal/snowball/danish"
	dutchrules "github.com/jpg/goardex/analysis/internal/snowball/dutch"
	esperantorules "github.com/jpg/goardex/analysis/internal/snowball/esperanto"
	estonianrules "github.com/jpg/goardex/analysis/internal/snowball/estonian"
	finnishrules "github.com/jpg/goardex/analysis/internal/snowball/finnish"
	greekrules "github.com/jpg/goardex/analysis/internal/snowball/greek"
	hindirules "github.com/jpg/goardex/analysis/internal/snowball/hindi"
	hungarianrules "github.com/jpg/goardex/analysis/internal/snowball/hungarian"
	indonesianrules "github.com/jpg/goardex/analysis/internal/snowball/indonesian"
	irishrules "github.com/jpg/goardex/analysis/internal/snowball/irish"
	lithuanianrules "github.com/jpg/goardex/analysis/internal/snowball/lithuanian"
	nepalirules "github.com/jpg/goardex/analysis/internal/snowball/nepali"
	norwegianrules "github.com/jpg/goardex/analysis/internal/snowball/norwegian"
	persianrules "github.com/jpg/goardex/analysis/internal/snowball/persian"
	polishrules "github.com/jpg/goardex/analysis/internal/snowball/polish"
	portugueserules "github.com/jpg/goardex/analysis/internal/snowball/portuguese"
	romanianrules "github.com/jpg/goardex/analysis/internal/snowball/romanian"
	"github.com/jpg/goardex/analysis/internal/snowball/runtime"
	russianrules "github.com/jpg/goardex/analysis/internal/snowball/russian"
	serbianrules "github.com/jpg/goardex/analysis/internal/snowball/serbian"
	sesothorules "github.com/jpg/goardex/analysis/internal/snowball/sesotho"
	swedishrules "github.com/jpg/goardex/analysis/internal/snowball/swedish"
	tamilrules "github.com/jpg/goardex/analysis/internal/snowball/tamil"
	turkishrules "github.com/jpg/goardex/analysis/internal/snowball/turkish"
	ukrainianrules "github.com/jpg/goardex/analysis/internal/snowball/ukrainian"
	yiddishrules "github.com/jpg/goardex/analysis/internal/snowball/yiddish"
	"github.com/jpg/goardex/analysis/irish"
	"github.com/jpg/goardex/analysis/lithuanian"
	"github.com/jpg/goardex/analysis/nepali"
	"github.com/jpg/goardex/analysis/norwegian"
	"github.com/jpg/goardex/analysis/persian"
	"github.com/jpg/goardex/analysis/polish"
	"github.com/jpg/goardex/analysis/portuguese"
	"github.com/jpg/goardex/analysis/romanian"
	"github.com/jpg/goardex/analysis/russian"
	"github.com/jpg/goardex/analysis/serbian"
	"github.com/jpg/goardex/analysis/sesotho"
	"github.com/jpg/goardex/analysis/swedish"
	"github.com/jpg/goardex/analysis/tamil"
	"github.com/jpg/goardex/analysis/turkish"
	"github.com/jpg/goardex/analysis/ukrainian"
	"github.com/jpg/goardex/analysis/yiddish"
)

var languages = map[string]struct {
	analyzer analysis.Analyzer
	stem     func(*runtime.Env) bool
}{
	"arabic":     {arabic.Analyzer, arabicrules.Stem},
	"armenian":   {armenian.Analyzer, armenianrules.Stem},
	"basque":     {basque.Analyzer, basquerules.Stem},
	"catalan":    {catalan.Analyzer, catalanrules.Stem},
	"czech":      {czech.Analyzer, czechrules.Stem},
	"danish":     {danish.Analyzer, danishrules.Stem},
	"dutch":      {dutch.Analyzer, dutchrules.Stem},
	"esperanto":  {esperanto.Analyzer, esperantorules.Stem},
	"estonian":   {estonian.Analyzer, estonianrules.Stem},
	"finnish":    {finnish.Analyzer, finnishrules.Stem},
	"greek":      {greek.Analyzer, greekrules.Stem},
	"hindi":      {hindi.Analyzer, hindirules.Stem},
	"hungarian":  {hungarian.Analyzer, hungarianrules.Stem},
	"indonesian": {indonesian.Analyzer, indonesianrules.Stem},
	"irish":      {irish.Analyzer, irishrules.Stem},
	"lithuanian": {lithuanian.Analyzer, lithuanianrules.Stem},
	"nepali":     {nepali.Analyzer, nepalirules.Stem},
	"norwegian":  {norwegian.Analyzer, norwegianrules.Stem},
	"persian":    {persian.Analyzer, persianrules.Stem},
	"polish":     {polish.Analyzer, polishrules.Stem},
	"portuguese": {portuguese.Analyzer, portugueserules.Stem},
	"romanian":   {romanian.Analyzer, romanianrules.Stem},
	"russian":    {russian.Analyzer, russianrules.Stem},
	"serbian":    {serbian.Analyzer, serbianrules.Stem},
	"sesotho":    {sesotho.Analyzer, sesothorules.Stem},
	"swedish":    {swedish.Analyzer, swedishrules.Stem},
	"tamil":      {tamil.Analyzer, tamilrules.Stem},
	"turkish":    {turkish.Analyzer, turkishrules.Stem},
	"ukrainian":  {ukrainian.Analyzer, ukrainianrules.Stem},
	"yiddish":    {yiddish.Analyzer, yiddishrules.Stem},
}

// TestLists compares the rules with Snowball's own lists of words, which are too large and
// have too many licences to be here:
//
//	git clone https://github.com/snowballstem/snowball-data
//	git -C snowball-data checkout 019921c3a41c2b70063ee3feb215a00c8e594597
//	SNOWBALL_DATA=$PWD/snowball-data go test -v -run TestLists ./analysis/internal/snowball
func TestLists(t *testing.T) {
	folder := os.Getenv("SNOWBALL_DATA")
	if folder == "" {
		t.Skip("SNOWBALL_DATA does not say where the lists are")
	}
	for name, l := range languages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in, want := lines(t, folder, name, "voc.txt"), lines(t, folder, name, "output.txt")
			if len(in) != len(want) || len(in) < 1000 {
				t.Fatalf("%d words, and %d answers", len(in), len(want))
			}
			for i, word := range in {
				env := runtime.NewEnv(word)
				if l.stem(env); env.Current() != want[i] {
					t.Errorf("%s becomes %s, not %s", word, env.Current(), want[i])
				}
			}

			// Someone who types a word should see it all the way.
			complete := l.analyzer.(analysis.Completer).Complete
			typed, missed, most := 0, 0, 0
			for i := 0; i < len(in); i += 1 + len(in)/2000 {
				found := l.analyzer.Analyze(nil, []byte(in[i]))
				if len(found) != 1 {
					continue
				}
				whole, letters := string(found[0].Word), []rune(in[i])
				for n := 3; n <= len(letters); n++ {
					prefix, others := complete([]byte(string(letters[:n])))
					typed, most = typed+1, max(most, len(others))
					if !strings.HasPrefix(whole, string(prefix)) && !slices.ContainsFunc(others, func(o []byte) bool { return string(o) == whole }) {
						if missed++; missed <= 5 {
							t.Logf("%s, of %s, does not find %s", string(letters[:n]), in[i], whole)
						}
					}
				}
			}
			t.Logf("%d words; %d of %d beginnings are missed, and one has %d others", len(in), missed, typed, most)
			if missed*4 > typed {
				t.Error("too many beginnings are missed")
			}
		})
	}
}

func lines(t *testing.T, folder, language, file string) []string {
	t.Helper()
	path := filepath.Join(folder, language, file)
	data, err := os.ReadFile(path)
	if err != nil { // the longest list is compressed
		f, err := os.Open(path + ".gz")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		z, err := gzip.NewReader(f)
		if err == nil {
			data, err = io.ReadAll(z)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

package docs

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	quotedPrice = regexp.MustCompile(`\$[0-9]`)
	codeFence   = regexp.MustCompile("(?ms)^[ \t]*```.*?^[ \t]*```[ \t]*$")
	monthYear   = regexp.MustCompile(`\b(January|February|March|April|May|June|July|August|September|October|November|December)\s+20[0-9]{2}\b`)
	outsideLink = regexp.MustCompile(`\]\(https://`)
)

// undatedComparison says what a reader could not check about a page that
// describes somebody else's product or price, or "" when there is nothing.
func undatedComparison(text string) string {
	switch {
	case !monthYear.MatchString(text):
		return "no month and year saying when it was reviewed"
	case !outsideLink.MatchString(text):
		return "no link to where the facts came from"
	}
	return ""
}

// A rival changes its prices and features without telling us. A page that says
// when it looked, and where, is honest after they change; one that does not is
// simply wrong, about somebody else's product.
func TestAPageAboutAnotherProductSaysWhenItWasReviewedAndLinksItsSource(t *testing.T) {
	checked := 0
	err := filepath.WalkDir("../../docs", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		// The index lists the comparisons; each page it links to carries its own date.
		comparison := filepath.Base(filepath.Dir(path)) == "alternatives" && d.Name() != "index.md"
		// A shell's $1 lives in a code block, and is not a price.
		if !comparison && !quotedPrice.MatchString(codeFence.ReplaceAllString(text, "")) {
			return nil
		}
		checked++
		if problem := undatedComparison(text); problem != "" {
			t.Errorf("%s has %s; re-read the source, then add both to the page", filepath.ToSlash(path), problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("found no comparison pages; the test is looking in the wrong place")
	}
}

func TestAComparisonWithoutADateOrASourceIsCaught(t *testing.T) {
	for _, c := range []struct {
		name, text string
		caught     bool
	}{
		{"dated and linked, over a line break", "Reviewed in October\n2026 from [their page](https://example.com/).", false},
		{"no date", "It costs $20, says [their page](https://example.com/).", true},
		{"no source", "It cost $20 in October 2026.", true},
	} {
		if got := undatedComparison(c.text) != ""; got != c.caught {
			t.Errorf("%s: caught = %v, want %v", c.name, got, c.caught)
		}
	}
}

package cli

import (
	"cmp"
	"slices"
	"strings"

	"github.com/romshark/icumsg"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
)

// minSimilarity is the least [textMatcher.similarity] at which
// a removed and a new TIK pair.
const minSimilarity = 0.5

// maxComparisons keeps pairing by similarity to about a second.
// Beyond it, only TIKs of equal text pair.
const maxComparisons = 1_000_000

// changedTIK is a new TIK whose messages keep the drafts of the TIK it replaced
// and its translations as outdated.
type changedTIK struct {
	text           codeparse.Text
	previousID     string   // ID of the replaced TIK.
	previousSource string   // Source message of the replaced TIK.
	locales        []string // Catalogs with outdated messages or drafts.
}

// keepChangedTranslations pairs added with the TIKs gone from scan, which native
// still holds, and keeps the translations of each removed TIK as outdated
// in the messages of the TIK that replaced it, together with their drafts.
func keepChangedTranslations(
	scan *codeparse.Scan, native *arb.File, added []codeparse.Text,
) []changedTIK {
	var removed []string
	for id := range native.Messages {
		if _, ok := scan.TextIndexByID.Get(id); !ok &&
			translatedLocales(scan, native, id) != nil {
			removed = append(removed, id)
		}
	}
	var changed []changedTIK
	for _, p := range pairChangedTIKs(native, added, removed) {
		c := changedTIK{
			text:           p.text,
			previousID:     p.removed,
			previousSource: native.Messages[p.removed].ICUMessage,
		}
		for catalog := range scan.Catalogs.SeqRead() {
			msg := catalog.ARB.Messages[p.text.IDHash]
			if catalog.ARB == native || msg.ICUMessage != "" {
				continue // Native or already translated.
			}
			old := catalog.ARB.Messages[p.removed]
			source, message := c.previousSource, old.ICUMessage
			if message == "" {
				// The removed TIK was outdated too, or has only a draft.
				source, message, _ = codeparse.Previous(old)
			}
			draft, hasDraft := codeparse.Draft(old)
			if message == "" && !hasDraft {
				continue
			}
			if message != "" {
				codeparse.SetPrevious(&msg, source, message)
			}
			if hasDraft {
				codeparse.SetDraft(&msg, draft)
			}
			catalog.ARB.Messages[p.text.IDHash] = msg
			c.locales = append(c.locales, catalog.ARB.Locale.String())
		}
		slices.Sort(c.locales)
		changed = append(changed, c)
	}
	return changed
}

// translatedLocales returns the sorted locales, besides native's, that translate
// message id, if only as outdated or in a draft. It returns nil for none.
func translatedLocales(scan *codeparse.Scan, native *arb.File, id string) []string {
	var locales []string
	for c := range scan.Catalogs.SeqRead() {
		if c.ARB == native {
			continue
		}
		msg := c.ARB.Messages[id]
		_, _, outdated := codeparse.Previous(msg)
		_, draft := codeparse.Draft(msg)
		if msg.ICUMessage != "" || outdated || draft {
			locales = append(locales, c.ARB.Locale.String())
		}
	}
	slices.Sort(locales)
	return locales
}

// tikPair is the ID of a removed TIK and the new TIK that replaces it.
type tikPair struct {
	removed string
	text    codeparse.Text
}

// pairChangedTIKs pairs each TIK of added at most once with a removed TIK:
// one of equal [sourceText], else the most similar one above minSimilarity,
// unless comparing would exceed maxComparisons. Ties go to the first added TIK
// by position and the first removed one by ID.
func pairChangedTIKs(
	native *arb.File, added []codeparse.Text, removed []string,
) []tikPair {
	added = slices.SortedFunc(slices.Values(added), func(a, b codeparse.Text) int {
		return comparePositions(a.Position, b.Position)
	})
	removed = slices.Sorted(slices.Values(removed))

	var pairs []tikPair
	paired := make([]bool, len(removed))
	byText := make(map[string][]int, len(removed)) // Indexes of removed.
	removedTexts := make([][]rune, len(removed))
	for i, id := range removed {
		text := sourceText(native.Messages[id])
		byText[text] = append(byText[text], i)
		removedTexts[i] = []rune(text)
	}
	var rest []int // Indexes of added left unpaired.
	for i, t := range added {
		text := sourceText(native.Messages[t.IDHash])
		if same := byText[text]; len(same) > 0 {
			byText[text] = same[1:]
			paired[same[0]] = true
			pairs = append(pairs, tikPair{removed[same[0]], t})
			continue
		}
		rest = append(rest, i)
	}
	if len(rest)*(len(removed)-len(pairs)) > maxComparisons {
		return pairs
	}

	type candidate struct {
		added, removed int
		similarity     float64
	}
	var (
		candidates []candidate
		matcher    textMatcher
	)
	for _, i := range rest {
		text := []rune(sourceText(native.Messages[added[i].IDHash]))
		for j := range removed {
			if paired[j] {
				continue
			}
			if s := matcher.similarity(text, removedTexts[j]); s >= minSimilarity {
				candidates = append(candidates, candidate{i, j, s})
			}
		}
	}
	// Stable: ties keep the order of added, then removed.
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		return cmp.Compare(b.similarity, a.similarity)
	})
	pairedAdded := make(map[int]bool, len(candidates))
	for _, c := range candidates {
		if pairedAdded[c.added] || paired[c.removed] {
			continue
		}
		pairedAdded[c.added], paired[c.removed] = true, true
		pairs = append(pairs, tikPair{removed[c.removed], added[c.added]})
	}
	return pairs
}

// sourceText returns the literal text of msg without plural and select options
// other than other, the only one a TIK writes.
func sourceText(msg arb.Message) string {
	var b strings.Builder
	tokens := msg.ICUMessageTokens
	for i := 0; i < len(tokens); i++ {
		switch t := tokens[i]; t.Type {
		case icumsg.TokenTypeLiteral:
			b.WriteString(t.String(msg.ICUMessage, tokens))
		case icumsg.TokenTypeOption,
			icumsg.TokenTypeOptionZero,
			icumsg.TokenTypeOptionOne,
			icumsg.TokenTypeOptionTwo,
			icumsg.TokenTypeOptionFew,
			icumsg.TokenTypeOptionMany,
			icumsg.TokenTypeOptionNumber:
			i = t.IndexEnd // Skip the option.
		}
	}
	return b.String()
}

// textMatcher measures text similarity, reusing its buffer.
type textMatcher struct{ row []int }

// similarity returns 1 minus the Levenshtein distance of a and b in runes
// over the length of the longer one. It returns 0 as soon as the result
// can't reach minSimilarity.
func (m *textMatcher) similarity(a, b []rune) float64 {
	longer, shorter := max(len(a), len(b)), min(len(a), len(b))
	if longer == 0 {
		return 1
	}
	limit := int(float64(longer) * (1 - minSimilarity)) // Largest distance allowed.
	if longer-shorter > limit {
		return 0
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	// Distances of a[:i] to each prefix of b.
	row := slices.Grow(m.row[:0], len(b)+1)[:len(b)+1]
	m.row = row
	for j := range row {
		row[j] = j
	}
	for i := range a {
		diagonal := row[0]
		row[0] = i + 1
		least := row[0]
		for j := range b {
			above := row[j+1]
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			row[j+1] = min(above+1, row[j]+1, diagonal+cost)
			diagonal = above
			least = min(least, row[j+1])
		}
		if least > limit {
			return 0
		}
	}
	d := row[len(b)]
	if d > limit {
		return 0
	}
	return 1 - float64(d)/float64(longer)
}

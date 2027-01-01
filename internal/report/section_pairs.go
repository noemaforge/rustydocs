package report

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/noemaforge/rustydocs/internal/parser"
)

// A sectionOrigin says where the text of a head section comes from.
type sectionOrigin struct {
	// base is the index of the base section that the head section continues,
	// or -1 when it is new.
	base int
	// absorbed lists the other base sections that are mostly in this one.
	absorbed []int
	// editedAt is the line of the first sentence that is not in the base
	// section, or the line after which text was removed from the page, or 0.
	// Moved text is not an edit.
	editedAt int
}

// originsOf finds where the sections of a page's head version come from.
//
// It follows sentences, not sections, because headings and places both
// mislead: renumbered steps trade headings, a page can repeat a heading, and a
// section can be moved, copied, split or merged. Each sentence of the base
// page is matched with at most one of the head page, so boilerplate in a new
// section does not make it an old one. Sections that have the most in common
// match first, and headings only break a tie. When a change copies a section
// and also rewords the original, the copy can be taken for the original:
// inserting a step that resembles the next one looks just the same.
//
// A section under its old headings is old when any of its text is. Under other
// headings, half of its text or half of the base section's has to match.
func originsOf(base, head []parser.Section) []sectionOrigin {
	mdx := isMDX(base) || isMDX(head)
	old, text := newPageText(base, mdx), newPageText(head, mdx)
	pairs := sectionPairs(old, text)
	matchWhole(old, text, pairs)
	matchEqual(old, text, pairs, func(u textUnit) string { return u.key }, true)
	matchEqual(old, text, pairs, func(u textUnit) string { return strings.TrimSpace(u.plain) }, false)
	matchReworded(old, text)
	matchParts(old, text)

	// kept[h][b] counts the words of head section h that were in section b.
	kept := make([]map[int]int, len(head))
	origins := make([]sectionOrigin, len(head))
	for h := range head {
		kept[h] = map[int]int{}
		total := 0
		for _, u := range text.section(h) {
			if u.match >= 0 && u.kept > 0 {
				kept[h][old.units[u.match].section] += u.kept
				total += u.kept
			}
		}
		origin := &origins[h]
		origin.base = -1
		from := slices.Sorted(maps.Keys(kept[h]))
		slices.SortStableFunc(from, func(a, b int) int { return cmp.Compare(kept[h][b], kept[h][a]) })
		if own := slices.IndexFunc(from, func(b int) bool { return old.paths[b] == text.paths[h] }); own >= 0 {
			origin.base = from[own]
		} else if len(from) > 0 && (2*total >= text.counts[h] || 2*kept[h][from[0]] >= old.counts[from[0]]) {
			origin.base = from[0]
		}
		for _, b := range from {
			if origin.base >= 0 && b != origin.base && 2*kept[h][b] >= old.counts[b] {
				origin.absorbed = append(origin.absorbed, b)
			}
		}
	}
	markEdits(old, text, origins)
	return origins
}

// markEdits sets editedAt where a section has a new sentence, and where base
// text is nowhere on the head page. Removed text belongs to the section that
// continues its own and has the nearest text before it, or else after it.
func markEdits(old, text *pageText, origins []sectionOrigin) {
	type place struct {
		section int
		key     string
	}
	count := func(p *pageText) (map[string]int, map[place]int) {
		total, in := map[string]int{}, map[place]int{}
		for _, title := range p.titles { // A heading can become text.
			for _, key := range titleKeys(title) {
				total[key]++
			}
		}
		for _, u := range p.units {
			total[u.key]++
			in[place{u.section, u.key}]++
		}
		return total, in
	}
	before, inBase := count(old)
	after, inHead := count(text)
	mark := func(h, line int) {
		if at := &origins[h].editedAt; *at == 0 || line < *at {
			*at = line
		}
	}
	for _, u := range text.units {
		if b := origins[u.section].base; b >= 0 && !u.exact && after[u.key] > before[u.key] && inHead[place{u.section, u.key}] > inBase[place{b, u.key}] {
			mark(u.section, u.first)
		}
	}

	// Sections that only absorbed a base section count when none continues it.
	continued := make([]bool, len(old.ranges))
	for _, o := range origins {
		if o.base >= 0 {
			continued[o.base] = true
		}
	}
	for b := range old.ranges {
		units := old.section(b)
		near := func(i int) int {
			m := units[i].match
			if m < 0 {
				return -1
			}
			if o := origins[text.units[m].section]; o.base == b || !continued[b] && slices.Contains(o.absorbed, b) {
				return m
			}
			return -1
		}
		next := make([]int, len(units)+1)
		next[len(units)] = -1
		for i := len(units) - 1; i >= 0; i-- {
			if next[i] = near(i); next[i] < 0 {
				next[i] = next[i+1]
			}
		}
		previous := -1
		for i, u := range units {
			if m := near(i); m >= 0 {
				previous = m
			}
			if u.exact || before[u.key] <= after[u.key] {
				continue
			}
			at, line := previous, 0
			if near(i) >= 0 { // It was reworded.
				line = text.units[at].first
			} else if at >= 0 {
				line = text.units[at].last
			} else if at = next[i]; at >= 0 {
				line = text.units[at].first
			}
			if at >= 0 && inHead[place{text.units[at].section, u.key}] < inBase[place{b, u.key}] {
				mark(text.units[at].section, line)
			}
		}
	}
}

// pairLimit bounds the pairs that one repeated word or heading suggests, and
// windowSize the units that are compared with one unit, so that the work does
// not grow with the square of the page.
const (
	pairLimit  = 400
	windowSize = 200
)

type sectionPair struct{ base, head int }

// sectionPairs lists the pairs of sections that share words or headings, in
// the order in which they get to match their text: first those that share the
// most, where a word counts less the more sections have it. What very many
// sections have suggests no pair.
func sectionPairs(old, text *pageText) []sectionPair {
	// Whole numbers, because the order of a map must not change a sum.
	votes := map[sectionPair]int{}
	vote := func(index func(*pageText) map[string][]int, weight int) {
		heads := index(text)
		for key, bs := range index(old) {
			hs := heads[key]
			if len(bs)*len(hs) > pairLimit {
				continue
			}
			for _, b := range bs {
				for _, h := range hs {
					votes[sectionPair{b, h}] += weight / max(len(bs), len(hs))
				}
			}
		}
	}
	bySection := func(keys func(*pageText) []string) func(*pageText) map[string][]int {
		return func(p *pageText) map[string][]int {
			sections := map[string][]int{}
			for i, key := range keys(p) {
				sections[key] = append(sections[key], i)
			}
			return sections
		}
	}
	byUnit := func(keys func(textUnit) []string) func(*pageText) map[string][]int {
		return func(p *pageText) map[string][]int {
			sections := map[string][]int{}
			for _, u := range p.units {
				for _, key := range keys(u) {
					if s := sections[key]; len(s) == 0 || s[len(s)-1] != u.section {
						sections[key] = append(s, u.section)
					}
				}
			}
			return sections
		}
	}
	vote(bySection(func(p *pageText) []string { return p.paths }), 0)
	vote(bySection(func(p *pageText) []string { return p.titles }), 0)
	vote(bySection(func(p *pageText) []string { return p.whole }), 0)
	vote(bySection(func(p *pageText) []string { return p.source }), 0)
	vote(byUnit(func(u textUnit) []string {
		if len(u.words) == 0 {
			return nil
		}
		return []string{u.plain}
	}), 1<<20)
	vote(byUnit(func(u textUnit) []string { return u.words }), 1<<20)

	headings := func(p sectionPair) int {
		switch {
		case old.paths[p.base] == text.paths[p.head]:
			return 0
		case old.titles[p.base] == text.titles[p.head]:
			return 1
		}
		return 2
	}
	pairs := slices.Collect(maps.Keys(votes))
	slices.SortFunc(pairs, func(a, b sectionPair) int {
		return cmp.Or(
			cmp.Compare(votes[b], votes[a]),
			cmp.Compare(headings(a), headings(b)),
			cmp.Compare(abs(a.base-a.head), abs(b.base-b.head)),
			cmp.Compare(a.head, b.head), cmp.Compare(a.base, b.base))
	})
	return pairs
}

func abs(n int) int { return max(n, -n) }

// matchWhole matches the sections whose text is the same, even when a change
// of formatting cut it into other units.
func matchWhole(old, text *pageText, pairs []sectionPair) {
	match := func(b, h int) {
		base, head := old.ranges[b], text.ranges[h]
		for i := base[0]; i < base[1]; i++ {
			old.units[i].match, old.units[i].exact = head[0], true
		}
		for i := head[0]; i < head[1]; i++ {
			u := &text.units[i]
			u.match, u.kept, u.exact = base[0], len(u.words), true
		}
	}
	// A section that has the same title and all of the text comes first in the
	// pairs. It is the same section, and not the copy that is equal.
	taken := map[*pageText]map[int]bool{old: {}, text: {}}
	isFree := func(p *pageText, i int) bool {
		return p.counts[i] > 0 && p.units[p.ranges[i][0]].match < 0 && !taken[p][i]
	}
	for _, pair := range pairs {
		if !isFree(old, pair.base) || !isFree(text, pair.head) {
			continue
		}
		if old.whole[pair.base] == text.whole[pair.head] || old.source[pair.base] == text.source[pair.head] {
			match(pair.base, pair.head)
		} else if old.titles[pair.base] == text.titles[pair.head] {
			taken[old][pair.base], taken[text][pair.head] = true, true
		}
	}
	// Sections that are like very many others are matched in their order.
	free := map[string][]int{}
	for b, whole := range old.whole {
		if isFree(old, b) {
			free[whole] = append(free[whole], b)
		}
	}
	for h, whole := range text.whole {
		if same := free[whole]; len(same) > 0 && isFree(text, h) {
			match(same[0], h)
			free[whole] = same[1:]
		}
	}
}

// matchEqual matches the units of paired sections that have the same key.
func matchEqual(old, text *pageText, pairs []sectionPair, key func(textUnit) string, exact bool) {
	type place struct {
		section int
		key     string
	}
	index := func(p *pageText) map[place][]int {
		free := map[place][]int{}
		for i, u := range p.units {
			if at := (place{u.section, key(u)}); u.match < 0 && at.key != "" {
				free[at] = append(free[at], i)
			}
		}
		return free
	}
	olds, heads := index(old), index(text)
	for _, pair := range pairs {
		// The shorter section is read, as a long one can have many pairs.
		p, section := text, pair.head
		if len(old.section(pair.base)) < len(text.section(pair.head)) {
			p, section = old, pair.base
		}
		for _, u := range p.section(section) {
			from, to := place{pair.base, key(u)}, place{pair.head, key(u)}
			if b, h := olds[from], heads[to]; u.match < 0 && len(b) > 0 && len(h) > 0 {
				olds[from], heads[to] = b[1:], h[1:]
				head := &text.units[h[0]]
				old.units[b[0]].match, old.units[b[0]].exact = h[0], exact
				head.match, head.kept, head.exact = b[0], len(head.words), exact
			}
		}
	}
}

// matchParts matches a sentence that is left with a longer one that contains
// it, in related sections: most of a sentence was removed, or much was added.
// Three words in a row are needed to tell it from chance.
func matchParts(old, text *pageText) {
	free := make([][]int, len(old.ranges))
	for i, u := range old.units {
		if u.match < 0 && u.prose {
			free[u.section] = append(free[u.section], i)
		}
	}
	byPath := map[string][]int{}
	for b, path := range old.paths {
		if len(free[b]) > 0 && len(byPath[path]) < windowSize/10 {
			byPath[path] = append(byPath[path], b)
		}
	}
	for h := range text.ranges {
		bases := slices.Clone(byPath[text.paths[h]])
		for _, u := range text.section(h) {
			if u.match >= 0 && u.kept > 0 {
				bases = append(bases, old.units[u.match].section)
			}
		}
		slices.Sort(bases)
		candidates := []int{}
		for _, b := range slices.Compact(bases) {
			candidates = append(candidates, free[b]...)
		}
		if len(candidates) == 0 {
			continue
		}
		start, end := text.ranges[h][0], text.ranges[h][1]
		for i := start; i < end; i++ {
			u := &text.units[i]
			if u.match >= 0 || !u.prose {
				continue
			}
			near := candidates
			if len(near) > windowSize {
				from := (len(near) - windowSize) * (i - start) / (end - start)
				near = near[from : from+windowSize]
			}
			best := -1
			for _, j := range near {
				v := old.units[j]
				shorter, longer := u.plain, v.plain
				if len(shorter) > len(longer) {
					shorter, longer = longer, shorter
				}
				n := min(len(u.words), len(v.words))
				if v.match < 0 && n >= 3 && n > u.kept && strings.Contains(longer, shorter) {
					best, u.kept = j, n
				}
			}
			if best >= 0 {
				u.match, old.units[best].match = best, i
			}
		}
	}
}

// matchReworded matches the units that are left and share at least half of the
// words of the longer one.
func matchReworded(old, text *pageText) {
	frequency := map[string]int{}
	for _, p := range []*pageText{old, text} {
		for _, u := range p.units {
			if u.match < 0 {
				for _, word := range u.words {
					frequency[word]++
				}
			}
		}
	}
	// Two units that share half of their words share one of the rarer half, so
	// only those are looked up.
	rareWords := func(u textUnit) []string {
		words := slices.Clone(u.words)
		slices.SortStableFunc(words, func(a, b string) int { return cmp.Compare(frequency[a], frequency[b]) })
		return slices.Compact(words[:len(words)/2+1])
	}
	index := map[string][]int{}
	for i, u := range old.units {
		if u.match < 0 && len(u.words) > 0 {
			for _, word := range rareWords(u) {
				index[word] = append(index[word], i)
			}
		}
	}
	related := map[sectionPair]bool{}
	for _, u := range text.units {
		if u.match >= 0 && u.kept > 0 {
			related[sectionPair{old.units[u.match].section, u.section}] = true
		}
	}
	type candidate struct {
		old, head, shared int
		share             float64
		related           bool
	}
	candidates := []candidate{}
	seen := map[int]int{}
	for i, u := range text.units {
		if u.match >= 0 || len(u.words) == 0 {
			continue
		}
		for _, word := range rareWords(u) {
			units := index[word]
			if len(units) > windowSize {
				at, _ := slices.BinarySearch(units, i*len(old.units)/len(text.units))
				from := min(max(0, at-windowSize/2), len(units)-windowSize)
				units = units[from : from+windowSize]
			}
			for _, j := range units {
				if last, ok := seen[j]; ok && last == i {
					continue
				}
				seen[j] = i
				v := old.units[j]
				longer := max(len(u.words), len(v.words))
				if 2*min(len(u.words), len(v.words)) < longer {
					continue
				}
				if shared := sharedWords(u.words, v.words); 2*shared >= longer {
					candidates = append(candidates, candidate{j, i, shared, float64(shared) / float64(longer),
						old.paths[v.section] == text.paths[u.section] || related[sectionPair{v.section, u.section}]})
				}
			}
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.related != b.related {
			if a.related {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.share, a.share), cmp.Compare(abs(a.old-a.head), abs(b.old-b.head)), cmp.Compare(a.head, b.head), cmp.Compare(a.old, b.old))
	})
	for _, c := range candidates {
		if u, v := &text.units[c.head], &old.units[c.old]; u.match < 0 && v.match < 0 {
			u.match, u.kept, v.match = c.old, c.shared, c.head
		}
	}
}

// sharedWords counts the words that two sorted lists have in common.
func sharedWords(a, b []string) int {
	shared := 0
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch cmp.Compare(a[i], b[j]) {
		case 0:
			shared++
			i, j = i+1, j+1
		case -1:
			i++
		default:
			j++
		}
	}
	return shared
}

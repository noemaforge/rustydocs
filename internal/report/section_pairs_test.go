package report

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/noemaforge/rustydocs/internal/parser"
)

// page splits "path: text" entries into sections. The last part of a
// slash-separated path is the heading.
func page(entries ...string) []parser.Section {
	sections := []parser.Section{}
	line := 1
	for _, entry := range entries {
		path, text, _ := strings.Cut(entry, ": ")
		headings := strings.Split(path, "/")
		title := headings[len(headings)-1]
		s := parser.Section{HeadingPath: headings, Title: title, IsHeader: true, StartLine: line, Text: "## " + title + "\n\n" + text + "\n"}
		line += strings.Count(s.Text, "\n") + 1
		sections = append(sections, s)
	}
	return sections
}

// describe renders origins as the base index, "+" for new text and "-LINE"
// for removed text, or "new".
func describe(origins []sectionOrigin) string {
	words := []string{}
	for _, o := range origins {
		word := "new"
		if o.base >= 0 {
			word = fmt.Sprint(o.base)
			if o.newText {
				word += "+"
			}
			if o.removedAfter > 0 {
				word += fmt.Sprintf("-%d", o.removedAfter)
			}
		}
		words = append(words, word)
	}
	return strings.Join(words, " ")
}

func TestOriginsOf(t *testing.T) {
	const (
		download = "Download the archive and unpack it."
		install  = "Run the installer as root."
		license  = "Version 1 needs a license key."
		login    = "Then log in again."
		unlike   = "Something else entirely happens here now."
	)
	for _, tt := range []struct {
		name       string
		base, head []parser.Section
		want       string
	}{
		{"unchanged", page("G/A: "+download, "G/B: "+install), page("G/A: "+download, "G/B: "+install), "0 1"},
		{"edited", page("A: " + download), page("A: " + download + " " + login), "0+"},
		{"reworded", page("A: the command checks policies and ignore files"), page("A: the command checks policies, ignore files and findings"), "0+"},
		{"replaced", page("A: " + download), page("A: " + unlike), "new"},
		{"one of many kept", page("A: " + download + "\n\n" + install + "\n\n" + license), page("A: " + install + "\n\n" + unlike + "\n\n" + unlike + " Or not."), "0+-3"},
		{"swapped", page("A: "+download, "B: "+install), page("B: "+install, "A: "+download), "1 0"},

		// Headings that repeat, move on or trade places.
		{"repeated heading swapped", page("Note: "+download, "Note: "+install), page("Note: "+install, "Note: "+download), "1 0"},
		{"repeated heading inserted", page("Note: "+download, "Note: "+install), page("Note: "+unlike, "Note: "+download, "Note: "+install), "new 0 1"},
		{"repeated heading deleted", page("Note: "+download, "Note: "+install, "Note: "+license), page("Note: "+install, "Note: "+license), "1 2"},
		{"renumbered", page("Step 1: "+download, "Step 2: "+install), page("Step 1: "+unlike, "Step 2: "+download, "Step 3: "+install+" "+login), "new 0 1+"},
		{"renumbered with boilerplate", page("Step 1: Run this:\n"+download, "Step 2: Run this:\n"+install), page("Step 1: Run this:\n"+unlike, "Step 2: Run this:\n"+download, "Step 3: Run this:\n"+install), "new 0 1"},
		{"step removed", page("Step 1: Run this:\n\n"+license, "Step 2: Run this:\n\n"+download, "Step 3: Run this:\n\n"+install), page("Step 1: Run this:\n\n"+download, "Step 2: Run this:\n\n"+install), "1 2"},
		{"traded", page("Setup: "+download, "Usage: "+install), page("Install: "+download+" "+login, "Setup: "+install+" "+login), "0+ 1+"},
		{"page title renamed", page("G: ", "G/A: "+download, "G/A/Next: Go on.", "G/B/Next: Go on."), page("H: ", "H/A: "+download, "H/A/Next: Go on.", "H/B/Next: Go on."), "new 1 2 3"},

		// Text that is copied, split, merged or moved.
		{"copied and edited", page("Linux: " + download + "\n" + install), page("Linux: "+download+"\n"+install+"\n\n"+login, "macOS: "+download+"\n"+install), "0+ new"},
		{"copied and every sentence reworded", page("G/User/Response: The call returns the new user."), page("G/Team/Response: The call returns the new user.", "G/User/Response: The call returns the new user object."), "0 new"},
		{"split", page("A: " + download + "\n\n" + install), page("A: "+download, "B: "+install), "0 0"},
		{"split and edited", page("A: " + download + "\n\n" + install), page("A: "+download, "B: "+install+" "+login), "0 0+"},
		{"merged", page("A: "+download, "B: "+install), page("A: " + download + "\n\n" + install), "0"},
		{"moved to another section", page("A: "+download+"\n\n"+license, "B: "+install), page("A: "+download, "B: "+install+"\n\n"+license), "0 1"},
		{"grown under a new heading", page("Setup: " + download), page("Setup and configuration: " + download + "\n\n" + unlike + " " + login + " " + unlike), "0+"},
		{"new heading and mostly replaced", page("A: " + download + " " + install + " " + license), page("B: " + install + " " + unlike + " " + unlike + " And more of it."), "new"},

		// Removed text is next to what was before it.
		{"removed", page("A: " + download + "\n\n" + license), page("A: " + download), "0-3"},
		{"removed first", page("A: " + license + "\n\n" + download), page("A: " + download), "0-3"},
		{"removed before a new section", page("A: "+download+"\n\n"+license, "B: "+install), page("A: "+download, "N: "+unlike, "B: "+install), "0-3 new 1"},
		{"removed with its section", page("A: "+download, "B: "+license), page("A: " + download), "0"},
		{"removed one of two", page("A: " + download + "\n\n" + license + "\n\n" + license), page("A: " + download + "\n\n" + license), "0"},

		// What is not text.
		{"only a fence kept", page("A: ```bash\nnpm install foo\n```"), page("A: ```bash\nyarn global add bar\n```"), "new"},
		{"only a tag kept", page("A: <Steps>\n" + download + "\n</Steps>"), page("A: <Steps>\n" + unlike + "\n</Steps>"), "new"},
		{"common words", page("A: Run the tool from the command line."), page("A: This page lists every option that the tool has, and the environment variables that change the default of one. Options on the command line win over both of them."), "new"},
		{"tag, fence and spaces changed", page("A: " + download + "\n\n```\ncode x\n```"), page("A: <Steps>\n\n" + download + "  \r\n\r\n```sh\r\ncode x\r\n```\r\n</Steps>"), "0"},
		{"rewrapped", page("A: Download the archive\nand unpack it. Run the\ninstaller as root."), page("A: Download the archive and\nunpack it. Run the installer\nas root."), "0"},
		{"no text", page("A: ", "B: ---"), page("A: ", "C: ---"), "new new"},
		{"an include is text", page("A: <Snippet file=\"a.mdx\" />"), page("A: <Snippet file=\"a.mdx\" />\n\n" + login), "0+"},
		{"no spaces between words", page("A: 文書を更新。次に保存する"), page("A: 文書を更新。次に保存しない"), "0+"},
		{"nothing before", nil, page("A: " + download), "new"},
		{"nothing after", page("A: " + download), nil, ""},
	} {
		if got := describe(originsOf(tt.base, tt.head)); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Random edits of a page whose sentences are all different, apart from some
// boilerplate, have one right answer.
func TestOriginsOfRandomEdits(t *testing.T) {
	type section struct {
		id      int // of the base section, or -1
		path    string
		text    []string
		added   bool
		removed bool
	}
	for seed := range uint64(3000) {
		random := rand.New(rand.NewPCG(seed, 29))
		words := 0
		sentence := func() string {
			words += 6
			return fmt.Sprintf("W%d w%d w%d w%d w%d w%dx.", words, words+1, words+2, words+3, words+4, words+5)
		}
		newSection := func(id int) section {
			s := section{id: id, path: fmt.Sprintf("G/Part %d/%s", random.IntN(4), []string{"Example", "Note", "Returns"}[random.IntN(3)])}
			if random.IntN(3) == 0 {
				s.text = append(s.text, "Run this:")
			}
			for range 2 + random.IntN(3) {
				s.text = append(s.text, sentence())
			}
			return s
		}
		base := []section{}
		for i := range 2 + random.IntN(6) {
			base = append(base, newSection(i))
		}
		head := []section{}
		for _, s := range base {
			s.text = slices.Clone(s.text)
			head = append(head, s)
		}
		for range 1 + random.IntN(4) {
			at := random.IntN(len(head))
			s := &head[at]
			switch random.IntN(6) {
			case 0:
				s.path = fmt.Sprintf("G/Renamed %d", random.IntN(100))
			case 1:
				// Under the headings of a deleted section, its boilerplate
				// would be kept text.
				added := newSection(-1)
				added.path = "New/" + added.path
				head = slices.Insert(head, at, added)
			case 2:
				if len(head) > 1 {
					head = slices.Delete(head, at, at+1)
				}
			case 3:
				random.Shuffle(len(head), func(i, j int) { head[i], head[j] = head[j], head[i] })
			case 4:
				s.text, s.added = slices.Insert(s.text, random.IntN(len(s.text)+1), sentence()), true
			case 5:
				// Keep enough text to recognize the section.
				if last := len(s.text) - 1; s.id >= 0 && !s.added && !s.removed && last > 1 {
					s.text, s.removed = slices.Delete(s.text, last, last+1), true
				}
			}
		}
		render := func(sections []section) []parser.Section {
			entries := []string{}
			for _, s := range sections {
				entries = append(entries, s.path+": "+strings.Join(s.text, []string{" ", "\n", "\n\n"}[seed%3]))
			}
			return page(entries...)
		}
		for i, got := range originsOf(render(base), render(head)) {
			want := head[i]
			if want.id < 0 {
				want.added, want.removed = false, false
			}
			if got.base != want.id || got.newText != want.added || (got.removedAfter > 0) != want.removed {
				t.Fatalf("seed %d, section %d: %+v, want %+v\nbase %+v\nhead %+v", seed, i, got, want, base, head)
			}
		}
	}
}

func TestPageText(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"sentences", "One two. Three\nfour! (Five?) Six", []string{"1-1 One two.", "1-2 Three four!", "2-2 (Five?)", "2-2 Six"}},
		{"not sentences", "1. Use v1.2. Then a.b", []string{"1-1 1. Use v1.2. Then a.b"}},
		{"no punctuation", "one two\nthree\n\nfour\nfive:", []string{"1-1 one two", "2-2 three", "4-5 four five:"}},
		{"blocks", "- one\n  more\n- two\n| a | b |\n<Tab title=\"x\">\ntext\n</Tab>", []string{"1-1 - one", "2-2 more", "3-3 - two", "4-4 | a | b |", "5-5 <Tab title=\"x\">", "6-6 text", "7-7 </Tab>"}},
		{"code", "````md\n  a. b\n```\n\nc\n````\nd", []string{"1-1 ````md", "2-2   a. b", "3-3 ```", "5-5 c", "6-6 ````", "7-7 d"}},
		{"inline code", "```a``` b\nc", []string{"1-1 ```a``` b", "2-2 c"}},
	} {
		got := []string{}
		for _, u := range newPageText([]parser.Section{{Text: tt.text, StartLine: 1}}).units {
			got = append(got, fmt.Sprintf("%d-%d %s", u.first, u.last, u.raw))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A change to every section of a long page must not take quadratic time.
func BenchmarkOriginsOf(b *testing.B) {
	pages := func(n int, text func(i int, edited bool) string) (base, head []parser.Section) {
		olds, news := []string{}, []string{}
		for i := range n {
			olds = append(olds, fmt.Sprintf("Section %d: %s", i, text(i, false)))
			news = append(news, fmt.Sprintf("Section %d: %s", i, text(i, true)))
		}
		return page(olds...), page(news...)
	}
	for name, text := range map[string]func(i int, edited bool) string{
		"bullets": func(i int, edited bool) string {
			line := strings.Repeat(fmt.Sprintf("* word%d the tool and a file of %d\n", i, i%50), 10)
			if edited {
				line = strings.ReplaceAll(line, "*", "-")
			}
			return line
		},
		"reworded": func(i int, edited bool) string {
			line := fmt.Sprintf("the tool reads the file and the option %d of it", i)
			if edited {
				line += " again"
			}
			return line + "\n\nRun the following command:"
		},
		"identical": func(_ int, edited bool) string {
			if edited {
				return "Run the following command again:"
			}
			return "Run the following command:"
		},
	} {
		base, head := pages(6000, text)
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				originsOf(base, head)
			}
		})
	}
}

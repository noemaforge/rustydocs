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

// describe renders origins as the base index, "&INDEX" for each absorbed
// section and "@LINE" for an edit, or "new".
func describe(origins []sectionOrigin) string {
	words := []string{}
	for _, o := range origins {
		word := "new"
		if o.base >= 0 {
			word = fmt.Sprint(o.base)
			for _, b := range o.absorbed {
				word += fmt.Sprintf("&%d", b)
			}
			if o.editedAt > 0 {
				word += fmt.Sprintf("@%d", o.editedAt)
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
	command := func(text string) string { return "Run the following command:\n\n```bash\n" + text + "\n```" }
	for _, tt := range []struct {
		name       string
		base, head []parser.Section
		want       string
	}{
		{"unchanged", page("G/A: "+download, "G/B: "+install), page("G/A: "+download, "G/B: "+install), "0 1"},
		{"edited", page("A: " + download), page("A: " + download + " " + login), "0@3"},
		{"reworded", page("A: the command checks policies and ignore files"), page("A: the command checks policies, ignore files and findings"), "0@3"},
		{"replaced", page("A: " + download), page("A: " + unlike), "new"},
		{"one of many kept", page("A: " + download + "\n\n" + install + "\n\n" + license), page("A: " + install + "\n\n" + unlike + "\n\n" + unlike + " Or not."), "0@3"},
		{"swapped", page("A: "+download, "B: "+install), page("B: "+install, "A: "+download), "1 0"},

		// Headings that repeat, move on or trade places.
		{"repeated heading swapped", page("Note: "+download, "Note: "+install), page("Note: "+install, "Note: "+download), "1 0"},
		{"repeated heading inserted", page("Note: "+download, "Note: "+install), page("Note: "+unlike, "Note: "+download, "Note: "+install), "new 0 1"},
		{"repeated heading deleted", page("Note: "+download, "Note: "+install, "Note: "+license), page("Note: "+install, "Note: "+license), "1 2"},
		{"similar one removed and parent renamed", page("API/Name: "+download+"\n"+install, "API/Pattern: "+download+"\n"+install+"\n"+login, "API/Flags: "+download+"\n"+login), page("Methods/Name: "+download+"\n"+install, "Methods/Flags: "+download+"\n"+login), "0 2"},
		{"renumbered", page("Step 1: "+download, "Step 2: "+install), page("Step 1: "+unlike, "Step 2: "+download, "Step 3: "+install+" "+login), "new 0 1@11"},
		{"traded", page("Setup: "+download, "Usage: "+install), page("Install: "+download+" "+login, "Setup: "+install+" "+login), "0@3 1@7"},
		{"page title renamed", page("G: ", "G/A: "+download, "G/A/Next: Go on.", "G/B/Next: Go on."), page("H: ", "H/A: "+download, "H/A/Next: Go on.", "H/B/Next: Go on."), "new 1 2 3"},

		// Steps that share more words than they have of their own.
		{"step inserted", page("Step 1: "+command("npm install"), "Step 2: "+command("npm start")), page("Step 1: "+command("node --version"), "Step 2: "+command("npm install"), "Step 3: "+command("npm start")), "new 0 1"},
		{"only step renumbered", page("Step 1: " + command("npm install")), page("Step 1: "+command("node --version"), "Step 2: "+command("npm install")), "new 0"},
		{"step inserted and next one reworded", page("Step 1: "+command("npm install"), "Step 2: "+command("npm start")), page("Step 1: "+command("node --version"), "Step 2: "+command("npm install --force"), "Step 3: "+command("npm start")), "new 0@14 1"},
		{"step removed", page("Step 1: "+command("npm install"), "Step 2: "+command("npm start")), page("Step 1: " + command("npm start")), "1"},
		{"steps swapped", page("Step 1: "+command("npm install"), "Step 2: "+command("npm start")), page("Step 1: "+command("npm start"), "Step 2: "+command("npm install")), "1 0"},
		{"heading renamed and its old one taken", page("Linux: " + command("apt install foo")), page("Debian: "+command("apt install foo"), "Linux: "+command("yum add foo")), "0 new"},

		// Text that is copied, split, merged or moved.
		// Indented code is code, and is read line by line.
		{"indented code fenced and edited", page("A: \n    git clone x\n    cd tool\n    ./configure --prefix=/usr/local\n    make\n    sudo make install"), page("A: ```bash\ngit clone x\ncd tool\n./configure --prefix=/opt/tool\nmake\nsudo make install\n```"), "0@6"},
		{"indented code fenced and split", page("A: " + download + "\n\n    tool start\n    tool status\n\n" + install + "\n\n    tool stop\n    tool clean"), page("A: ", "A/Start: "+download+"\n\n```\ntool start\ntool status\n```", "A/Stop: "+install+"\n\n```\ntool stop\ntool clean\n```"), "new 0 0"},
		{"lines of indented code swapped", page("A: " + download + "\n\n    one two\n    three four"), page("A: " + download + "\n\n    three four\n    one two"), "0"},
		{"tag in indented code", page("A: " + download + "\n\n    <b>word</b>"), page("A: " + download + "\n\n    <strong>word</strong>"), "0@3"},
		{"list in indented code", page("A: " + download + "\n\n    - word\n    - two"), page("A: " + download + "\n\n    word\n    - two"), "0@5"},
		{"indented code in a list", page("A: 1. Run it:\n\n       one *two*\n\n   Or *not*."), page("A: 1. Run it:\n\n       one _two_\n\n   Or _not_."), "0@5"},
		{"indented text in a list", page("A: 1. Run it.\n\n    Or *not*."), page("A: 1. Run it.\n\n    Or _not_."), "0"},
		{"quote in a list item", page("A: 1. " + download + "\n\n    > [!NOTE]\n    > You need *curl*.\n\n    Click *Next*.\n\n        one *two*\n\n2. " + install), page("A: 1. " + download + "\n\n    > [!NOTE]\n    > You need _curl_.\n\n    Click _Next_.\n\n        one _two_\n\n2. " + install), "0@10"},
		{"fence after a quote in a list item", page("A: 1. " + download + "\n\n    > " + login + "\n\n    ```\n    run it\n    ```\n\n2. " + install), page("A: 1. " + download + "\n\n    > " + login + "\n\n    ```bash\n    run it\n    ```\n\n2. " + install), "0"},
		{"list in a quote", page("A: > 1. Run it:\n>\n>     Use *this*.\n\n    one *two*"), page("A: > 1. Run it:\n>\n>     Use _this_.\n\n    one _two_"), "0@7"},
		{"first line of code", page("A: ```bash Linux\nrun it\n```\n\n```js\nrun this\n```"), page("A: ```sh title=\"Linux\" {1,3}\nrun it\n```\n\n```jsx App.jsx live /user.id/ /user.name/\nrun this\n```"), "0"},
		{"footnote wrapped before a number", page("A: [^1]:Smith, *Journal* vol. 12. Pages 3 and 4."), page("A: [^1]: Smith, _Journal_ vol.\n12. Pages 3 and 4."), "0"},
		{"item after a footnote in an item", page("A: 1. " + download + "\n\n   [^1]: One.\n2. " + install), page("A: 1. " + download + "\n\n   [^1]: One.\n3. " + install), "0"},
		{"items that start with a footnote", page("A: 1. [^1]: One thing.\n2. [^2]: Two things.\n\n" + download), page("A: 1. [^1]: One thing.\n3. [^2]: Two things.\n\n" + download), "0"},
		{"list in a footnote", page("A: [^1]: Two ways:\n    - one\n    - two\n\n    Some *text* here."), page("A: [^1]: Two ways:\n    - one\n    - two\n\n    Some _text_ here."), "0"},
		{"quote in a footnote", page("A: [^1]: They said:\n    > One.\n    >\n    > Two.\n\n    Some *text* here."), page("A: [^1]: They said:\n    > One.\n    >\n    > Two.\n\n    Some _text_ here."), "0"},
		{"code after a footnote in a quote", page("A: > [^1]: One.\n\n    code *x*"), page("A: > [^1]: One.\n\n    code _x_"), "0@5"},
		{"indented text of a footnote", page("A: [^1]: " + download + "\n\n    It is *not* kept.\n\n" + install), page("A: [^1]: " + download + "\n\n    It is _not_ kept.\n\n" + install), "0"},
		{"indented text in a note", page("A: !!! note\n\n    Run *it* now."), page("A: !!! note\n\n    Run _it_ now."), "0"},
		{"indented code next to a note", page("A: !!! note\n    Run *it* now.\n\n" + download + "\n\n    one two\n    three four"), page("A: !!! note\n\n    Run _it_ now.\n\n" + download + "\n\n```\none two\nthree four\n```"), "0"},
		{"indented code in a note", page("A: !!! note\n\n    Run *it* now.\n\n        one *two*"), page("A: !!! note\n\n    Run _it_ now.\n\n        one _two_"), "0@7"},
		{"indented text in notes", page("A: ??? \"Title\"\n\n    Run *it* now.\n\n!!!note\n\n    Use *it* now.\n\n===+ \"Tab\"\n\n    Stop *it* now."), page("A: ??? \"Title\"\n\n    Run _it_ now.\n\n!!!note\n\n    Use _it_ now.\n\n===+ \"Tab\"\n\n    Stop _it_ now."), "0"},
		{"indented text in notes with odd titles", page("A: !!! note \"The \"foo\" option\"\n\n    Run *it* now.\n\n!!! définition \"X\"\n\n    Use *it* now.\n\n=== \"The \"foo\" tab\"\n\n    Stop *it* now."), page("A: !!! note \"The \"foo\" option\"\n\n    Run _it_ now.\n\n!!! définition \"X\"\n\n    Use _it_ now.\n\n=== \"The \"foo\" tab\"\n\n    Stop _it_ now."), "0"},
		{"indented code after marks alone", page("A: !!!\n\n    one *two*"), page("A: !!!\n\n    one _two_"), "0@5"},
		{"indented text in a tab", page("A: === \"Linux\"\n\n    Run *it* now."), page("A: === \"Linux\"\n\n    Run _it_ now."), "0"},
		{"code is fenced with the first component", page("A: Run this:\n\n    one two \\\n      three\n    four\n\n" + download), page("A: Run this:\n\n```bash\none two \\\n  three\nfour\n```\n\n<Note>\n" + download + "\n</Note>"), "0"},
		{"code is kept with the first component", page("A: Run this:\n\n    one two \\\n      three\n    four\n\n" + download), page("A: Run this:\n\n    one two \\\n      three\n    four\n\n<Note>\n" + download + "\n</Note>"), "0"},
		{"indented text in a component", page("A: <Tab>\n\n    Run *it* now.\n\n</Tab>\n\n" + download), page("A: <Tab>\n\n    Run _it_ now.\n\n</Tab>\n\n" + download + "\n"), "0"},
		{"indented tildes", page("A: See this:\n\n    x.f()\n    ~~~~\n\n" + download), page("A: See this:\n\n```\nx.f()\n~~~~\n```\n\n" + download), "0"},
		{"link definitions moved", page("A: [a]: https://a.b\n[c]: https://c.d\n[e]: https://e.f"), page("A: [c]: https://c.d\n[e]: https://e.f\n[a]: https://a.b"), "0"},
		{"link definition wrapped", page("A: [a b]: https://a.b 'A b'\n[c]: https://c.d"), page("A: [a b]:\n  https://a.b\n  'A b'\n[c]:\n  https://c.d"), "0"},
		{"link definitions without a space moved", page("A: [a]:https://a.b\n[c]:https://c.d"), page("A: [c]:https://c.d\n[a]:https://a.b"), "0"},
		{"odd link definitions moved", page("A: [a]: https://a.b \"A \\\"b\\\" c\"\n[c]: https://c.d \"C\"{:target=\"_blank\"}"), page("A: [c]: https://c.d \"C\"{:target=\"_blank\"}\n[a]: https://a.b \"A \\\"b\\\" c\""), "0"},
		{"wrapped link definition edited", page("A: [a]:\n  https://a.b\n[c]:\n  https://c.d"), page("A: [a]:\n  https://a.b\n[c]:\n  https://c.e"), "0@5"},
		{"text like a link definition", page("A: [Note]: Deprecated (use *the\nother* one) now."), page("A: [Note]: Deprecated (use _the\nother_ one) now."), "0"},
		{"text after a link definition", page("A: [a]: https://a.b\n" + download), page("A: [a]: https://a.b\n\n" + download), "0"},
		{"footnotes wrapped", page("A: " + download + "\n\n[^1]: " + install + "\n[^2]: " + login), page("A: " + download + "\n\n[^1]:\n    " + strings.Replace(install, " ", "\n    ", 2) + "\n\n[^2]: " + login), "0"},

		// Text that becomes a heading, and back.
		{"text becomes a heading", page("A: " + download + "\n\n**`--force`**\n\n" + install), page("A: "+download, "A/`--force`: "+install), "0 0"},
		{"heading becomes text", page("A: "+download, "A/Is it *so*? Yes {#so}: "+install), page("A: " + download + "\n\nIs it *so*?\nYes\n\n" + install), "0&1"},
		{"numbered text becomes a heading", page("A: " + download + "\n\n**1. Force it**\n\n" + install), page("A: "+download, "A/1. Force it: "+install), "0 0"},
		{"numbered heading becomes text", page("A: "+download, "A/1. Force it: "+install), page("A: " + download + "\n\n**1. Force it**\n\n" + install), "0&1"},
		{"text with a colon becomes a heading", page("A: " + download + "\n\n**Example:**\n\n" + install), page("A: "+download, "A/Example: "+install), "0 0"},
		{"heading becomes text with a colon", page("A: "+download, "A/Example: "+install), page("A: " + download + "\n\n**Example:**\n\n" + install), "0&1"},
		{"text with dots becomes a heading", page("A: " + download + "\n\n**And more...**\n\n" + install), page("A: "+download, "A/And more...: "+install), "0 0"},
		{"item becomes a heading", page("A: " + download + "\n\n1. Force it\n\n" + install), page("A: "+download, "A/1. Force it ##: "+install), "0 0"},

		{"long comment edited", page("A: <!-- YAML\nadded: v1\n\n- version: NEXT\n-->\n" + download + "\n{/* one\n\ntwo */} " + install), page("A: <!-- YAML\nadded: v1\n\n- version: v2\n-->\n" + download + "\n" + install), "0"},
		{"comment without an end", page("A: <!-- one\n\n" + download), page("A: <!-- one\n\n" + download + " " + login), "0@5"},
		{"tag in a word", page("A: The CO2 is 1st<br>here."), page("A: The CO<sub>2</sub> is 1<sup>st</sup><br />here."), "0"},
		{"tag closed", page("A: <img src=\"a.png\">\n\n" + download), page("A: <img src=\"a.png\" />\n\n" + download), "0"},
		{"number at the start of a line", page("A: The server listens on port\n8080. Change it."), page("A: The server listens on port\n9090. Change it."), "0@3"},
		{"list renumbered", page("A: 1. one\n2. two\n5. three"), page("A: 1. one\n3. two\n4. three"), "0"},

		// Characters that are not formatting.
		{"comparison edited", page("A: Files of more than (>10 MB) fail."), page("A: Files of more than (<10 MB) fail."), "0@3"},
		{"comparison in a table edited", page("A: | Pro | <10 ms |"), page("A: | Pro | 10 ms |"), "0@3"},
		{"version operator edited", page("A: Needs pandas>=2.0 to run."), page("A: Needs pandas=2.0 to run."), "0@3"},
		{"underscore edited", page("A: Set _JAVA_OPTIONS to change it."), page("A: Set JAVA_OPTIONS to change it."), "0@3"},
		{"asterisk edited", page("A: All *.md files are read."), page("A: All .md files are read."), "0@3"},
		{"link edited", page("A: See [it](https://a.b/#Ruby_/_Crystal)."), page("A: See [it](https://a.b/#Ruby/Crystal)."), "0@3"},
		{"cell moved edited", page("A: | Windows | | ✅ |"), page("A: | Windows | ✅ | |"), "0@3"},
		{"cell moved to the end edited", page("A: | size | 10 | |"), page("A: | size | | 10 |"), "0@3"},
		{"placeholder edited", page("A: Replace \\<org> with yours."), page("A: Replace \\<owner> with yours."), "0@3"},
		{"generic type edited", page("A: Returns ``Array<string>`` or null."), page("A: Returns ``Array<number>`` or null."), "0@3"},
		{"indented code edited", page("A:     docker run <image> bash"), page("A:     docker run <container> bash"), "0@3"},
		{"glob edited", page("A:     rm -rf build/*"), page("A:     rm -rf build/"), "0@3"},
		{"checkbox edited", page("A: - [ ] Support Windows"), page("A: - [x] Support Windows"), "0@3"},
		{"brace edited", page("A: ```json\n{\n  \"a\": {\n    \"b\": 1\n}\n```"), page("A: ```json\n{\n  \"a\": {\n    \"b\": 1\n  }\n}\n```"), "0@8"},
		{"only symbols in common", page("A: ```\n{\n" + "one two" + "\n}\n```"), page("A: ```\n{\nthree four\n}\n```"), "new"},

		// Removed here, although another section has a new sentence like it.
		{"removed and a similar one added", page("A: "+download+"\n\nRun the database migration script.", "B: "+install), page("A: "+download, "B: "+install+"\n\nDo not run the database migration script anymore."), "0@3 1@9"},
		{"versions shifted", page("Current: Version 2 is supported.\n\n"+download, "Previous: Version 1 is supported.\n\n"+install), page("Current: Version 3 is supported.\n\n"+download, "Previous: Version 2 is supported.\n\n"+install), "0@3 1@11"},

		// The new text is elsewhere in the section, or its old text still is.
		{"value used elsewhere", page("A: ```yaml\ncache:\n  enabled: true\nlogs:\n  enabled: false\n```"), page("A: ```yaml\ncache:\n  enabled: true\nlogs:\n  enabled: true\n```"), "0@7"},
		{"step used elsewhere", page("A: 1. Click **Next**.\n2. Type a name.\n3. Click **Save**."), page("A: 1. Click **Next**.\n2. Type a name.\n3. Click **Next**."), "0@5"},
		{"line repeated", page("A: " + download + "\n\n" + install), page("A: " + download + "\n\n" + install + "\n\n" + download), "0@7"},

		{"copied and edited", page("Linux: " + download + "\n" + install), page("Linux: "+download+"\n"+install+"\n\n"+login, "macOS: "+download+"\n"+install), "0@6 new"},
		{"copied and trimmed", page("Linux: "+download+"\n"+install+"\n\n"+login, "macOS: "+download+"\n"+install), page("Linux: " + download + "\n" + install), "0@4"},
		{"copied and reworded", page("G/User/Response: The call returns the new user."), page("G/Team/Response: The call returns the new user.", "G/User/Response: The call returns the new user object."), "0 new"},
		{"split", page("A: " + download + "\n\n" + install), page("A: "+download, "B: "+install), "0 0"},
		{"split and edited", page("A: " + download + "\n\n" + install), page("A: "+download, "B: "+install+" "+login), "0 0@7"},
		{"split into a summary and details", page("A: " + download + " " + install + " " + license + " " + login), page("A: "+download+" "+unlike, "A reference: "+install+" "+license+" "+login), "0@3 0"},
		{"merged", page("A: "+download, "B: "+install), page("A: " + download + "\n\n" + install), "0&1"},
		{"moved to another section", page("A: "+download+"\n\n"+license, "B: "+install), page("A: "+download, "B: "+install+"\n\n"+license), "0 1&0"},
		{"moved up, and the next one removed", page("A: Welcome.", "B: "+download+"\n\n"+license+"\n\n"+install+"\n\n"+login), page("A: Welcome.\n\n"+download, "B: "+install+"\n\n"+login), "0 1@9"},
		{"grown under a new heading", page("Setup: " + download), page("Setup and configuration: " + download + "\n\n" + unlike + " " + login + " " + unlike), "0@5"},
		{"new heading and mostly replaced", page("A: " + download + " " + install + " " + license), page("B: " + install + " " + unlike + " " + unlike + " And more of it."), "new"},

		// Removed text is next to what was before it.
		{"removed", page("A: " + download + "\n\n" + license), page("A: " + download), "0@3"},
		{"removed first", page("A: " + license + "\n\n" + download), page("A: " + download), "0@3"},
		{"removed before a new section", page("A: "+download+"\n\n"+license, "B: "+install), page("A: "+download, "N: "+unlike, "B: "+install), "0@3 new 1"},
		{"removed with its section", page("A: "+download, "B: "+license), page("A: " + download), "0"},
		{"removed from a wrapped sentence", page("A: The job runs every night,\nuploads the archive,\ndeletes old archives\nand writes a log."), page("A: The job runs every night,\nuploads the archive,\nand writes a log."), "0@3"},
		{"most of a sentence removed", page("A: The job runs every night, uploads the archive to the bucket, deletes older archives and writes a log."), page("A: The job runs every night."), "0@3"},
		{"much added to a sentence", page("A: The job runs every night."), page("A: The job runs every night, uploads the archive to the bucket, deletes older archives and writes a log."), "0@3"},

		// What is not text.
		{"only a fence kept", page("A: ```bash\nnpm install foo\n```"), page("A: ```bash\nyarn global add bar\n```"), "new"},
		{"only a tag kept", page("A: <Steps>\n" + download + "\n</Steps>"), page("A: <Steps>\n" + unlike + "\n</Steps>"), "new"},
		{"common words", page("A: Run the tool from the command line."), page("A: This page lists every option that the tool has, and the environment variables that change the default of one. Options on the command line win over both of them."), "new"},
		{"wrapped in tags", page("A: " + download + "\n\n```\ncode x\n```\n\n<Note>" + login + "</Note>"), page("A: <Steps>\n\n" + download + "  \r\n\r\n```sh\r\n  code x\r\n```\r\n</Steps>\n<!-- why -->\n:::note\n<Note>\n  " + login + "\n</Note>\n:::"), "0"},
		{"rewrapped", page("A: Download the archive\nand unpack it. Run the\ninstaller as root."), page("A: Download the archive and\nunpack it. Run the installer\nas root."), "0"},
		{"rewrapped without punctuation", page("A: * download the archive\n  and unpack it\n* run it"), page("A: - download the\n  archive and unpack it\n- run it"), "0"},
		{"rewrapped quote", page("A: > Download the archive\n> and unpack it."), page("A: > Download the\n> archive and unpack\n> it."), "0"},
		{"rewrapped without spaces", page("A: 文書を更新\nする。"), page("A: 文書を\n更新する。"), "0"},
		{"periods removed", page("A: - download the archive\n  and unpack it.\n- run the installer\n  as root."), page("A: - download the archive\n  and unpack it\n- run the installer\n  as root"), "0@3"},
		{"realigned table", page("A: | a | b |\n|---|---|\n| one | two |"), page("A: | a   | b   |\n|-----|:----|\n| one | two |"), "0"},
		{"reformatted", page("A: Use *only* the __official__ installer\\_x of <https://a.b/c_d>.\n***\n* one\n* two"), page("A: Use _only_ the **official** installer_x of https://a.b/c_d.\n\n---\n\n- one\n\n- two"), "0"},
		{"reformatted tags", page("A: <Card title=\"One\" href=\"/two\">Read it. Use it.</Card>\n\n:::tip[My tip]\nText\n:::"), page("A: <Card\n  title=\"One\"\n  href=\"/two\"\n>\n  Read it.\n  Use it.\n</Card>\n\n:::tip[My tip]\n\nText\n\n:::"), "0"},
		{"code is fenced", page("A: Run this:\n`npm install`\n\n    npm start"), page("A: Run this:\n\n`npm install`\n\n```\nnpm start\n```"), "0"},
		{"lazy quote", page("A: > Download it\nand unpack it."), page("A: > Download it\n> and unpack it."), "0"},
		{"table gets pipes", page("A: a | b\n--- | ---\n`one` | two"), page("A: | a     | b   |\n| ----- | --- |\n| `one` | two |"), "0"},
		{"code is fenced with symbols", page("A: Use this:\n\n    {\n      \"a\": \"*\"\n    }\n\n    curl x.sh | sh <file> \\"), page("A: Use this:\n\n```json\n{\n  \"a\": \"*\"\n}\n```\n\n```\ncurl x.sh | sh <file> \\\n```"), "0"},
		{"code span rewrapped", page("A: Try it: `brew\ninstall <b> <formula>`, or *not*."), page("A: Try it:\n`brew install <b> <formula>`,\nor _not_."), "0"},
		{"fence in a list item", page("A: 1. ```bash\n   npm install\n   ```\n2. Open *Settings* and wait."), page("A: 1. ```bash\n   npm install\n   ```\n2. Open _Settings_ and wait."), "0"},
		{"nested emphasis", page("A: ***One** two* and __three *four*__, **five\nsix. Seven.** __init__.py"), page("A: _**One** two_ and **three _four_**, __five six.\nSeven.__ **init**.py"), "0"},
		{"glob in code edited", page("A: The files in `src/*` are read."), page("A: The files in `src/` are read."), "0@3"},
		{"pipe in code edited", page("A: ```bash\na b | c d\n```"), page("A: ```bash\na b || c d\n```"), "0@4"},
		{"no text", page("A: ", "B: ---"), page("A: ", "C: ---"), "new new"},
		{"an include is text", page("A: <Snippet file=\"a.mdx\" />"), page("A: <Snippet file=\"a.mdx\" />\n\n" + login), "0@5"},
		{"no spaces between words", page("A: 文書を更新。次に保存する"), page("A: 文書を更新。次に保存しない"), "0@3"},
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
				s.text = append(s.text, "To do this in a terminal, run the following command:")
			}
			for range 1 + random.IntN(4) {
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
			if want.id < 0 && got.base >= 0 && !slices.ContainsFunc(head, func(s section) bool { return s.id == got.base }) {
				continue // It looks like the deleted section that it replaces.
			}
			if got.base != want.id || got.absorbed != nil || (got.editedAt > 0) != (want.id >= 0 && (want.added || want.removed)) {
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
		{"sentences", "One two. Three\nfour! (Five?) Six", []string{"1-1 one two", "1-2 three four", "2-2 five", "2-2 six"}},
		{"not sentences", "Use v1.2. Then a.b", []string{"1-1 use v1 2 then a b"}},
		{"blocks", "1. one\n   more\n- [ ] two\n| a | b |\n<Tab title=\"x\">\ntext\n</Tab>\n> a\nb", []string{"1-2 one more", "3-3 two", "4-4 a b", "5-6 tab title x text", "8-8 a", "9-9 b"}},
		{"code", "> ````md\n>   a. b\n> ```\n>\n> c\n> ````\nd", []string{"2-2 a b", "3-3 ", "5-5 c", "7-7 d"}},
		{"inline code", "```a``` b\nc", []string{"1-2 a b c"}},
		{"scripts", "नमस्ते। फिर", []string{"1-1 नमस्ते", "1-1 फिर"}},
	} {
		got := []string{}
		for _, u := range newPageText([]parser.Section{{Text: tt.text, StartLine: 1}}, false).units {
			got = append(got, fmt.Sprintf("%d-%d %s", u.first, u.last, strings.TrimSpace(u.plain)))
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

package prose

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

const citation = ":contentReference[oaicite:7]{index=2}"

func strictConfig() *config.Config {
	return &config.Config{Prose: config.ProsePolicy{Preset: config.PresetStrict}}
}

func scan(text string, cfg *config.Config) FileScan {
	return ScanMarkdown("fixture.md", []byte(text), cfg)
}

func hasFinding(findings []Finding, pack, rule string) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool { return f.Pack == pack && f.Rule == rule })
}

func TestPacks(t *testing.T) {
	cfg := strictConfig()
	cfg.Prose.Placeholders = []string{`\{\{[A-Z_]+\}\}`}
	cases := []struct {
		pack, rule, flagged, clean string
	}{
		{"artifacts", "chat-citation", "The result is documented " + citation + ".", "The result is recorded in issue 7."},
		{"artifacts", "chat-citation", "The record has 【2:3†source】.", "The third record has a timestamp."},
		{"artifacts", "chat-citation", "The record ends with turn0search2.", "The record gives turn 2 a timestamp."},
		{"chatbot-voice", "knowledge-cutoff", "As of my last training update, the parser accepts one field.", "The parser accepts one field in v1."},
		{"chatbot-voice", "assistant-identity", "As a large language model, I cannot open that file.", "The process cannot open that file."},
		{"artifacts", "placeholder", "Install release {{VERSION}}.", "Install release 1.2.3."},
		{"chatbot-voice", "praise", "Great question about the parser.", "The parser returns an empty list."},
		{"chatbot-voice", "opener", "Certainly! The parser returns an empty list.", "The parser returns an empty list."},
		{"chatbot-voice", "offer", "Let me know if the parser fails.", "Open an issue if the parser fails."},
		{"chatbot-voice", "service-closer", "I hope this helps.", "Pass a path to the parser."},
		{"vocabulary", "ai-word", "The guide delves into the parser.", "The guide describes the parser."},
		{"vocabulary", "inflation", "The parser marks a turning point.", "The parser replaces the old reader."},
		{"vocabulary", "analysis-tail", "The parser saves a copy, ensuring the file stays available.", "The parser saves a copy so the file stays available."},
		{"vocabulary", "signposting", "Additionally, the parser checks the length.", "The parser checks the length."},
		{"vocabulary", "filler", "Pass a flag in order to use the parser.", "Pass a flag to use the parser."},
		{"vocabulary", "change-summary", "The parser changed for better readability.", "The parser now accepts one option per line."},
		{"cadence", "colon-lead-in", "The fix: use one parser.", "Use one parser for the records."},
		{"cadence", "verification-lead-in", "Checked the logs: the parser stopped.", "The logs show where the parser stopped."},
		{"cadence", "escalation", "Even worse, the parser stopped.", "The parser stopped at the last record."},
		{"cadence", "question-reveal", "The result? The parser stopped.", "The parser stopped at the last record."},
		{"cadence", "fragment-run", "One file. One command. Done.", "One command writes both records to one file."},
		{"cadence", "reveal", "That's exactly what the parser does.", "The parser validates one record per line."},
		{"cadence", "kicker", "That's the whole trick.", "The parser skips a blank first record."},
		{"cadence", "contrast", "It's the parser, not the reader.", "The parser removes the trailing space."},
		{"cadence", "candor", "To be honest, the parser stopped.", "The parser stopped at input line 8."},
		{"parallelism", "not-just", "The parser checks not only the tag but also the length.", "The parser checks the tag and length."},
		{"parallelism", "not-x", "It is not the reader, it is the parser.", "The parser reads the length."},
		{"parallelism", "no-x-no-y", "No file, no log, just a warning.", "The reader prints a warning."},
		{"parallelism", "trailing-negation", "The reader prints the value, no guessing.", "The reader prints the actual value."},
		{"typography", "em-dash", "The parser stopped \u2014 see the log.", "The parser stopped. See the log."},
		{"typography", "spaced-en-dash", "The record applies to years 2024 \u2013 2025.", "The record applies to years 2024\u20132025."},
		{"typography", "curly-quote", "The parser prints \u201Cready\u201D.", "The parser prints \"ready\"."},
		{"typography", "emoji", "The parser stopped \U0001F680.", "The parser stopped."},
		{"headings", "title-case", "## The New Parser", "## The new parser"},
		{"headings", "horizontal-rule", "The parser reads the tags.\n\n***\n\nThe reader reports the length.", "The parser reads the tags.\n\nThe reader reports the length."},
		{"volatile", "measurement", "The gate takes 5.7s on a warm cache.", "The gate reuses its cache between runs."},
		{"volatile", "measurement", "The hook adds ~3,900 characters of context.", "The hook adds the current policy to the context."},
		{"volatile", "measurement", "The request limit is 32 MiB.", "The request limit is set by the gateway."},
		{"volatile", "measurement", "The cache hit rate is 85%.", "The cache serves repeated reads."},
		{"volatile", "count", "The gate runs 17 checks.", "The gate runs every enabled check."},
		{"volatile", "count", "The audit reported 79 passing.", "The audit reported every plan as passing."},
		{"volatile", "line-reference", "The limit lives in core/audit.sh:212.", "The limit lives in core/audit.sh."},
		{"volatile", "line-reference", "The limit lives in `internal/gate/runner.go:40-52`.", "The limit lives in `internal/gate/runner.go`."},
		{"identifiers", "commit-id", "The fix landed in 0c609f243954.", "The fix landed in the release."},
		{"identifiers", "commit-id", "Compare with `4ee267aa`.", "Compare with the tagged release."},
		{"identifiers", "run-id", "Run 13254 passed on the runner.", "The scheduled run passed on the runner."},
		{"timeless", "time-relative", "The parser currently accepts one field.", "The parser accepts one field."},
		{"timeless", "time-relative", "The flag stays off for now.", "The flag stays off until the user enables it."},
		{"density", "sentence-length", sentence(41), sentence(40)},
		{"density", "sentence-length", "- " + sentence(41), "- " + sentence(40)},
		{"density", "paragraph-length", paragraphOf(5, 30), paragraphOf(4, 30)},
		{"density", "parentheticals", "The parser (v2) reads tags (and labels) from files (or pipes).", "The parser (v2) reads tags (and labels) from files."},
		{"density", "section-length", sectionOf(4), sectionOf(3)},
		{"density", "section-length", strings.Repeat(paragraphOf(3, 38)+"\n\n", 4), paragraphOf(3, 38)},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprintf("%s/%s/%d", tc.pack, tc.rule, i), func(t *testing.T) {
			if found := scan(tc.flagged, cfg).Findings; !hasFinding(found, tc.pack, tc.rule) {
				t.Fatalf("missing %s/%s: %v", tc.pack, tc.rule, found)
			}
			if found := scan(tc.clean, cfg).Findings; len(found) != 0 {
				t.Fatalf("matched the clean control: %v", found)
			}
		})
	}
}

func TestMarkdownSkippedRegions(t *testing.T) {
	cfg := strictConfig()
	marker := "<!-- gate:allow-prose -->"
	cases := []struct{ name, prefix string }{
		{"front-matter", "\ufeff---\r\nsummary: " + citation + "\r\n..."},
		{"backtick-fence", "````go\n```\n" + citation + "\n```` trailing\n" + citation + "\n`````"},
		{"tilde-fence", "~~~~\n```\n" + citation + "\n~~~~~~"},
		{"fence-in-list", "- Read the example:\n  ~~~\n  " + citation + "\n  ~~~"},
		{"indented-code", "The parser reads the tags.\n\n    " + citation + "\n\n\t" + citation},
		{"indented-code-in-list", "1. Install:\n\n        " + citation + " " + marker},
		{"indented-code-after-atx", "# Install\n    " + citation},
		{"indented-code-after-setext", "Install\n=======\n    " + citation},
		{"indented-code-after-fence", "```\nexample\n```\n    " + citation},
		{"indented-code-after-break", "Install below.\n***\n    " + citation},
		{"inline-code", "The parser reads `` `" + citation + "` `` before it validates the length."},
		{"multiline-inline-code", "The parser reads ``" + citation + "\nlabel " + marker + "`` before it validates the length."},
		{"html-block", "<div class=\"" + citation + "\">\n" + citation + "\n</div>"},
		{"raw-html-block", "<SCRIPT>\n\n" + citation + "\n</ScRiPt>"},
		{"html-declaration", "<![CDATA[\n" + citation + "\n]]>"},
		{"html-comment", "The reader <!-- " + citation + "\nignores " + citation + " --> and checks the input."},
		{"standalone-html-comment", "<!-- " + citation + "\n~~~\n" + citation + " -->"},
		{"destinations", "Read [the record](https://example.com/oaicite_(7) 'Great question') and ![the diagram](<a/" + citation + ">)."},
		{"reference-destinations", "Read [the record][Great question] and ![the diagram][oaicite].\n\n[Great question]:\n  <https://example.com/oaicite>\n  \"" + citation + "\"\n[oaicite]: /assets/diagram.svg"},
		{"normalized-forward-reference", "Read [the record][ GREAT\tquestion ].\n\n[Great question]: /target"},
		{"escaped-table-pipe", "| a | b |\n| - | - |\n| `x \\| " + citation + " \\| y` | z |"},
		{"autolinks", "See <https://example.com/oaicite> or email <oaicite@example.com>."},
		{"quote", "> Quote starts here.\n> " + citation + "\n" + citation},
		{"quote-fence", "> ```\n> " + citation + "\n> ```"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.prefix + "\n\n" + citation
			found := scan(text, cfg)
			wantLine := strings.Count(tc.prefix, "\n") + 3
			if len(found.Findings) != 1 || found.Findings[0].Line != wantLine || found.Findings[0].Rule != "chat-citation" {
				t.Fatalf("want only the citation on line %d, got %v", wantLine, found.Findings)
			}
			if len(found.Markers) != 0 {
				t.Fatalf("found markers in skipped text: %v", found.Markers)
			}
		})
	}
}

func TestMarkdownVisibleTextAndUnits(t *testing.T) {
	text := "## The reader? The reader.\n\nSetext heading\n==============\n\n" +
		"- The reader checks the\n  tag. It returns the value.\n\n" +
		"    More  details belong to the list.\n\n" +
		"| Operation | Detail |\n| --- | --- |\n| [read](read.md) | " + citation + ". Second sentence. |\n\n" +
		"Read [Great question](read.md) and ![turn0search1](picture.svg)."
	result := scan(text, strictConfig())
	want := []Unit{
		{1, "The reader? The reader."}, {3, "Setext heading"},
		{6, "The reader checks the tag."}, {7, "It returns the value."},
		{9, "More details belong to the list."},
		{11, "| Operation | Detail |"}, {13, "| read | " + citation + ". Second sentence. |"},
		{15, "Read Great question and turn0search1."},
	}
	if !slices.Equal(result.Units, want) {
		t.Fatalf("want units %#v, got %#v", want, result.Units)
	}
	if len(result.Findings) != 3 || result.Findings[0].Line != 13 || result.Findings[1].Line != 15 || result.Findings[2].Line != 15 {
		t.Fatalf("want table finding and two label findings, got %v", result.Findings)
	}
}

func TestCadenceAllowsColonLabels(t *testing.T) {
	for _, text := range []string{
		"The fix: [use one parser](parser.md).",
		"- The fix: use one parser.",
		"The fix: `reader --verify` before publishing.",
		"The fix:\n- Parse one record per line.",
	} {
		if found := scan(text, strictConfig()).Findings; len(found) != 0 {
			t.Errorf("matched a colon label %q: %v", text, found)
		}
	}
}

func TestOrdinaryMarkdownRemainsVisible(t *testing.T) {
	cases := []string{
		"An unmatched ` keeps " + citation + " visible.",
		"An escaped \\` keeps " + citation + " visible.",
		"- The reader checks the tag.\n\n    The output includes " + citation + ".",
		"The first paragraph starts here.\n    The same paragraph includes " + citation + ".",
		"> ```\n> Example text.\n> ```\nThe paragraph includes " + citation + ".",
		"## " + citation,
	}
	for i, text := range cases {
		if found := scan(text, strictConfig()).Findings; !hasFinding(found, config.PackArtifacts, "chat-citation") {
			t.Errorf("case %d: missing citation finding: %v", i, found)
		}
	}
}

func TestMarkdownArtifactLines(t *testing.T) {
	cases := []struct {
		name, text string
		lines      []int
	}{
		{"unclosed inline comment", "Type <!-- to open.\n\nLater " + citation, []int{3}},
		{"inline comment across heading", "The reader <!-- " + citation + "\n# This is a heading\n" + citation + " --> validates the input.", []int{1, 3}},
		{"short inline comment", "The reader <!--> " + citation + " --> checks input.", []int{1}},
		{"task item starts with quote punctuation", "- [ ] > The record shows " + citation + ".", []int{1}},
		{"task item starts with fence punctuation", "- [x] ~~~ The record shows " + citation + ".", []int{1}},
		{"task item starts with an HTML tag", "- [ ] <div> The record shows " + citation + ".", []int{1}},
		{"indented quote code does not have a lazy line", ">     $ make install\nThe next line shows " + citation + ".", []int{2}},
		{"nested indented quote code", "> >\t    $ make install\nThe next line shows " + citation + ".", []int{2}},
		{"indented continuation of a quoted paragraph", "> The example starts here:\n>     $ make install\nThen read " + citation + ".", nil},
		{"type seven HTML starts a block in a quote", "> <img src=\"diagram.png\">\nThe next line shows " + citation + ".", []int{2}},
		{"type seven HTML stays inline in a quoted paragraph", "> The example starts here:\n> <img src=\"diagram.png\">\nThen read " + citation + ".", nil},
		{"quoted HTML block stays open on marked lines only", "> <div>\n> > Read " + citation + ".\n> </div>\nThe next line shows " + citation + ".", []int{4}},
		{"quoted setext heading ends the paragraph", "> Title\n> ====\nThe next line shows " + citation + ".", []int{3}},
		{"quoted table rows are not paragraphs", "> | Step | Entry |\n> | - | - |\n> | Read | " + citation + " |\nThe next line shows " + citation + ".", []int{4}},
		{"short inline comment with dash", "The reader <!---> " + citation + " --> checks input.", []int{1}},
		{"single token footnote", "The parser stopped.[^1]\n\n[^1]: " + citation, []int{3}},
		{"indented footnote body", "The parser stopped.[^1]\n[^1]:\n    " + citation, []int{3}},
		{"escaped footnote label", "The parser stopped.[^a\\b]\n\n[^a\\b]: " + citation, []int{3}},
		{"undefined references", "[3†source][5†source]\n\n[source: 1][source: 2]", []int{1, 1, 3, 3}},
		{"reference label in fenced code", "[result][3†source]\n\n```\n[3†source]: /record\n```", []int{1}},
		{"reference definitions do not start indented code", "[record]: /record\n    " + citation, []int{2}},
		{"quote list keeps lazy paragraph text quoted", "> - Quoted text\nType <!-- to comment.\n" + citation, nil},
		{"indented list is lazy quoted prose", "> The reply had sources:\n    - turn0search3 shows the latency.\n\nOutside " + citation, []int{4}},
		{"indented fence is lazy quoted prose", "> The export ended with a fence:\n    ```\n    " + citation + "\n\nOutside " + citation, []int{5}},
		{"type seven HTML cannot interrupt a lazy quote", "> The format allows inline HTML.\n<span>\n    - quoted detail\n" + citation + "\n\nOutside " + citation, []int{6}},
		{"unindented list interrupts a quote", "> The reply had sources:\n- " + citation, []int{2}},
		{"HTML block closed by another raw tag", "<pre>\n" + citation + "\n</ScRiPt>\n" + citation, []int{4}},
		{"unescaped pipe breaks code span", "| a | b |\n| - | - |\n| `x | " + citation + " | y` |", []int{3}},
		{"lazy continuation keeps list fence scoped", "- Read the file.\nThe next step follows.\n  ```\n  " + citation + "\nOutside the list " + citation, []int{5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var lines []int
			result := scan(tc.text, &config.Config{})
			for _, f := range result.Findings {
				if f.Pack == config.PackArtifacts && f.Rule == "chat-citation" {
					lines = append(lines, f.Line)
				}
			}
			if !slices.Equal(lines, tc.lines) {
				t.Fatalf("want citations on %v, got %v", tc.lines, result.Findings)
			}
		})
	}
}

func TestPlaceholdersAcrossCodeSpans(t *testing.T) {
	cfg := &config.Config{Prose: config.ProsePolicy{Placeholders: []string{`TBD.*`, `\[TODO[^\]]*\]`, `\{\{[A-Z_]+\}\}`}}}
	text := "TBD, see `release.md`.\n\n[TODO: describe `--flag`]\n\nShow `{{VERSION}}` as code."
	for _, result := range [][]Finding{scan(text, cfg).Findings, CheckText("message", text, CommitMessage, cfg)} {
		if len(result) != 2 || result[0].Line != 1 || result[1].Line != 3 || result[0].Rule != "placeholder" || result[1].Rule != "placeholder" {
			t.Errorf("want placeholders on lines 1 and 3, got %v", result)
		}
	}
}

func TestMarkerIsLineScoped(t *testing.T) {
	marker := "<!-- gate:allow-prose -->"
	text := citation + " " + marker + " " + marker + "\nThe second line has " + citation + ".\n\n" + marker
	result := scan(text, strictConfig())
	if !slices.Equal(result.Markers, []int{1, 4}) {
		t.Fatalf("want marker lines [1 4], got %v", result.Markers)
	}
	if len(result.Findings) != 1 || result.Findings[0].Line != 2 {
		t.Fatalf("want only the finding on line 2, got %v", result.Findings)
	}
}

func TestTableMarkerAfterLastPipe(t *testing.T) {
	header := "| Step | Entry |\n| --- | --- |\n"
	text := header + "| Parse | " + citation + " | <!-- gate:allow-prose -->\n| Write | " + citation + " |"
	result := scan(text, strictConfig())
	if !slices.Equal(result.Markers, []int{3}) || len(result.Findings) != 1 || result.Findings[0].Line != 4 {
		t.Fatalf("want a marker on line 3 and a finding on line 4; got %v and %v", result.Markers, result.Findings)
	}
	quoted := scan(header+"| Parse | "+citation+" | `<!-- gate:allow-prose -->`", strictConfig())
	if len(quoted.Markers) != 0 || len(quoted.Findings) != 1 || quoted.Findings[0].Line != 3 {
		t.Fatalf("marker inside code should not exempt the row: %v, %v", quoted.Markers, quoted.Findings)
	}
}

func TestCheckTextModes(t *testing.T) {
	text := "Great question.\nThe parser returns \u201Cempty\u201D " + citation + ".\n`turn0search1` <!-- gate:allow-prose -->"
	for _, ctx := range []Context{Document, DocComment, CommitMessage} {
		for _, cfg := range []*config.Config{{}, {Prose: config.ProsePolicy{Block: []string{"typography"}}}, strictConfig()} {
			findings := CheckText("message", text, ctx, cfg)
			if len(findings) != 4 || findings[0].Line != 1 || findings[3].Line != 2 {
				t.Fatalf("context %d: expected four findings on lines 1 and 2, got %v", ctx, findings)
			}
			for _, f := range findings {
				want := config.ModeAdvisory
				if f.Pack == "artifacts" || cfg.Prose.Preset == config.PresetStrict || slices.Contains(cfg.Prose.Block, f.Pack) || f.Pack == "chatbot-voice" && ctx == CommitMessage {
					want = config.ModeBlock
				}
				if f.Mode != want {
					t.Errorf("context %d: %s mode = %d, want %d", ctx, f.Pack, f.Mode, want)
				}
			}
		}
	}
	text = citation + " <!-- gate:allow-prose -->"
	if found := CheckText("message", text, CommitMessage, &config.Config{}); len(found) != 1 || found[0].Mode != config.ModeBlock {
		t.Errorf("comment marker exempted a commit finding: %v", found)
	}
}

func TestCitationArtifacts(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"fix(fhir): follow contentReference when expanding", false},
		{"Compare the ContentReference type with the old page type.", false},
		{"The export includes an oai_citation field.", false},
		{"The record shows " + citation, true},
		{"The record shows [oai_citation:1‡en.wikipedia.org](https://en.wikipedia.org/wiki/Independent_Together).", true},
		{`The record shows ({"attribution":{"attributableIndex":"1009-1"}}).`, true},
		{`The record shows ]({"attribution":{"attributableIndex":"1009-1"}).`, true},
		{`The record shows ^[She was born in 1939.]({"attribution":{"attributableIndex":"1009-1"}}).`, true},
		{`The record shows ({“attribution”:{“attributableIndex”:“3795-0”}}).`, true},
		{"The record shows 【29†L582-L589】.", true},
		{"The record shows 【85†L261-269】.", true},
		{"The record shows [attached_file:1].", true},
		{"The record shows citeturn0search0.", true},
		{"The record shows citeturn0search0turn0news2.", true},
		{"The record shows fileciteturn0file0.", true},
		{"The identifiers are xciteturn0search0 and fileciteturn0file0suffix.", false},
		{"The record shows [web:1].", true},
		{"The record shows \uEA010\uEA02.", true},
		{"The attributableIndex and attached_file fields are present.", false},
		{"The record contains only \uEA01 and \uEA02.", false},
		{"The record shows `({\"attribution\":{\"attributableIndex\":\"1009-1\"}})`.", false},
	}
	cfg := &config.Config{}
	for _, tc := range cases {
		for _, result := range [][]Finding{scan(tc.text, cfg).Findings, CheckText("", tc.text, DocComment, cfg), CheckText("", tc.text, CommitMessage, cfg)} {
			if hasFinding(result, config.PackArtifacts, "chat-citation") != tc.want {
				t.Errorf("%q: want chat-citation=%t, got %v", tc.text, tc.want, result)
			}
		}
	}
}

func TestTechnicalCommitMessages(t *testing.T) {
	cfg := &config.Config{}
	for _, text := range []string{
		"feat(hook): flag the session as an AI agent",
		"fix(router): pick the replica based on available information",
		"docs(contributing): tell readers to feel free to open drafts",
		"fix(parser): record when the client prints Certainly!",
		"fix(Certainly!): check the parenthesis delimiter",
		"fix(router): pick the replica by latency\n\nThe router picks the replica with the lowest latency\nbased on available information from the health checks.",
		"fix(router): pick the replica by latency\n\nThe router picks the replica with the lowest latency, based on available information from the health checks.",
		"fix(router): pick the replica by latency\n\nThe router picks the replica with the lowest latency,\nbased on available information from the health checks.",
		"docs(contributing): explain drafts\n\nTell contributors that they can\nfeel free to open a draft pull request before review.",
		"fix(hook): label the session\n\nThe extension runs the tool\nas an AI agent, so the read note names the policy.",
		"fix(retry): record why you are right to retry here",
		"docs: cite a good catch rate in the benchmark",
		"fix(ui): record that the form can say \"Happy to help\"",
		"docs: record `as of my last update` in the classifier fixture",
		"fix(parser): preserve the quote `Sure! Here's a sample.`",
	} {
		if got := CheckText("message", text, CommitMessage, cfg); len(got) != 0 {
			t.Errorf("%q: matched ordinary commit wording: %v", text, got)
		}
	}
	cases := []struct{ text, rule string }{
		{"fix(parser): As an AI, I cannot read the logs.", "assistant-identity"},
		{"fix(parser): As an AI language model, I cannot read the logs.", "assistant-identity"},
		{"fix(parser): Based on the available information, the parser stopped.", "availability"},
		{"fix(parser): Feel free to ask for a revision.", "offer"},
		{"fix(parser): Certainly! The reader validates one value.", "opener"},
		{"fix(parser)!: Of course! The reader validates one value.", "opener"},
		{"fix: validate one value\n\nCertainly! The reader checks the length.", "opener"},
		{"fix: keep retries\n\nAs an AI assistant, I cannot run the tests.", "assistant-identity"},
		{"fix: keep retries\n\nI am sorry, but as an AI, I cannot run the tests.", "assistant-identity"},
		{"fix: keep retries\n\nAs an AI developed by OpenAI, I cannot run the tests.", "assistant-identity"},
		{"fix: keep retries\n\nAs an AI model, I do not have access to the logs.", "assistant-identity"},
		{"fix: keep retries\n\nIf you have any questions, feel free to reach out.", "offer"},
		{"fix: keep retries\n\nThe timeout, based on available information, is 30 seconds.", "availability"},
		{"fix: keep retries\n\nIf you have any questions,\nfeel free to reach out.", "offer"},
		{"fix: keep retries\n\nThe reader checks the length.\t\r\n  Feel free to ask for a revision.", "offer"},
		{"fix: keep retries\n\nWhich output was saved?\nAs an AI assistant, I cannot read the logs.", "assistant-identity"},
		{"fix: keep retries\n\nSkip malformed entries!\nBased on available information, the parser stopped.", "availability"},
		{"fix: keep retries\n\nPass an alternate path\n \t\nFeel free to ask for a revision.", "offer"},
		{"fix: keep retries\n\n- adjust the retry count\nCertainly! The parser now handles tabs.", "opener"},
		{"fix: keep retries\n\n  1. adjust the retry count\r\nCertainly! The parser now handles tabs.", "opener"},
		{"fix: keep retries\n\nNotes for reviewers:\nFeel free to ask for a revision.", "offer"},
		{"fix: keep retries\n\nSure! Here's a concise commit message for these changes.", "opener"},
		{"fix: keep retries\n\nGood catch, that value was wrong.", "praise"},
		{"fix: keep retries\n\nNice catch! The index is now zero-based.", "praise"},
		{"fix: keep retries\n\nHappy to help!", "offer"},
		{"fix: keep retries\n\nThanks for asking, happy to help!", "offer"},
		{"fix: keep retries\n\nYou\u2019re right, this belongs in the cache.", "praise"},
		{"fix: keep retries\n\nAs of my last update, this is not supported.", "knowledge-cutoff"},
		{"fix: handle nil config\n\nNote: As of my last update, the API accepts nil.", "knowledge-cutoff"},
		{"fix: handle nil config (as of my last update, the API accepts nil).", "knowledge-cutoff"},
		{"fix: let the API accept nil as of my last update", "knowledge-cutoff"},
		{"fix: handle nil config (up to my knowledge cutoff, the API accepts nil).", "knowledge-cutoff"},
		{"fix: let the API accept nil as of my latest training", "knowledge-cutoff"},
		{"fix: keep retries\n\nHere's a commit message that summarizes the changes:", "opener"},
		{"fix: keep retries\nAs an AI assistant, I cannot run the tests.", "assistant-identity"},
		{"Keep retries\nAs an AI assistant, I cannot run the tests.", "assistant-identity"},
	}
	for _, tc := range cases {
		got := CheckText("message", tc.text, CommitMessage, cfg)
		if !slices.ContainsFunc(got, func(f Finding) bool { return f.Rule == tc.rule && f.Mode == config.ModeBlock }) {
			t.Errorf("%q: want blocking %s, got %v", tc.text, tc.rule, got)
		}
	}
}

func TestIntroduced(t *testing.T) {
	cfg := strictConfig()
	cases := []struct {
		name, base, current string
		lines               []int
	}{
		{"move and reflow", "The record contains " + citation + ".\n\nRead the log.", "Read the log.\n\nThe record contains\n" + citation + ".", nil},
		{"replace at same count", "The old record contains " + citation + ".", "The new record contains " + citation + ".", []int{1}},
		{"second copy on its own line", citation + ".", citation + ".\n" + citation + ".", []int{2}},
		{"second copy on the same line", citation + ".", citation + ". " + citation + ".", []int{1}},
		{"edit another sentence", citation + ". Read the log.", citation + ". Read the other log.", nil},
		{"add within a sentence run", "One file. One command.", "One file. One command. Done.", []int{1}},
		{"line scoped marker copy", citation + ". <!-- gate:allow-prose -->", citation + ".\n" + citation + ". <!-- gate:allow-prose -->", []int{1}},
		{"hidden text edit", "Read [the log](old.md) to find " + citation + ".", "Read [the log](new.md) to find " + citation + ".", nil},
		{"table interrupts a paragraph", "The flags are:\n| Flag | Meaning |\n| - | - |\n| old | " + citation + " |\n| new | old text |", "The flags are:\n| Flag | Meaning |\n| - | - |\n| old | " + citation + " |\n| new | new text |", nil},
		{"one-column table interrupts a paragraph", "The meanings are:\nMeaning\n:---:\n" + citation + "\nold text", "The meanings are:\nMeaning\n:---:\n" + citation + "\nnew text", nil},
		{"pad table cells", "|Read|Detail|\n|-|-|\n|Parse|" + citation + "|", "| Read | Detail |\n| - | - |\n| Parse | " + citation + " |", nil},
		{"edit padded table cell", "|Read|Detail|\n|-|-|\n|Parse|" + citation + "|", "| Read | Detail |\n| - | - |\n| Write | " + citation + " |", []int{3}},
		{"add a shortcut reference definition", "See [the guide] for the " + citation + " details.", "See [the guide] for the " + citation + " details.\n\n[the guide]: docs/guide.md", nil},
		{"add a collapsed reference definition", "See [the guide][] for the " + citation + " details.", "See [the guide][] for the " + citation + " details.\n\n[the guide]: docs/guide.md", nil},
		{"link resolution changes rendered sentence boundaries", "Read [the manual](old.md). See [the guide.][ref] The entry shows " + citation + ".", "Read [the manual](new.md). See [the guide.][ref] The entry shows " + citation + ".\n\n[ref]: /guide", nil},
		{"remove a definition exposing an unchanged label", "See [the guide][oaicite].\n\n[oaicite]: /guide", "See [the guide][oaicite].", nil},
		{"real edit after a resolved link", "See [the long first guide][ref].\nAn old report shows " + citation + ".\n\n[ref]: /guide", "See [the long first guide][ref].\nA new report shows " + citation + ".\n\n[ref]: /guide", []int{2}},
		{"fewer table columns", "| Step | Entry | Note |\n| - | - | - |\n| Parse | " + citation + " | old |", "| Step | Entry |\n| - | - |\n| Parse | " + citation + " | old |", nil},
		{"more table columns reveal untouched cell", "| Step | Entry |\n| - | - |\n| | | " + citation + " |", "| Step | Entry | Note |\n| - | - | - |\n| | | " + citation + " |", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			introduced := Introduced(scan(tc.current, cfg), scan(tc.base, cfg))
			var lines []int
			for _, f := range introduced {
				lines = append(lines, f.Line)
			}
			if !slices.Equal(lines, tc.lines) {
				t.Fatalf("want findings on %v, got %v", tc.lines, introduced)
			}
		})
	}
	advisory := scan("Great question about the parser.", &config.Config{})
	if got := Introduced(advisory, FileScan{}); len(got) != 0 {
		t.Errorf("advisory findings were introduced: %v", got)
	}
}

func TestNewMarkers(t *testing.T) {
	marker := " <!-- gate:allow-prose -->"
	cfg := strictConfig()
	cases := []struct {
		name, base, current string
		lines               []int
	}{
		{"move", "Read the log." + marker, "The parser stopped.\n\nRead the log." + marker, nil},
		{"add to unchanged text", "Read the log.", "Read the log." + marker, []int{1}},
		{"add on separate line", "Read the log.", "Read the log.\n" + marker, []int{2}},
		{"copy", "Read the log." + marker, "Read the log." + marker + "\nRead the log." + marker, []int{2}},
		{"edit the marked sentence", "Read the log." + marker, "Read the other log." + marker, []int{1}},
		{"edit another line of the marked sentence", "The source shows " + citation + marker + "\nin the old log.", "The source shows " + citation + marker + "\nin the new log.", nil},
		{"toggle the checkbox on a marked task", "- [ ] Read " + citation + marker, "- [x] Read " + citation + marker, nil},
		{"edit before the marked line's code span", "Read `the\nrecord` for " + citation + marker, "Read the\nrecord` for " + citation + marker, nil},
		{"keep a marker in a table that interrupts a paragraph", "The flags are:\n| Flag | Meaning |\n| - | - |\n| old | " + citation + " |" + marker + "\n| new | old text |", "The flags are:\n| Flag | Meaning |\n| - | - |\n| old | " + citation + " |" + marker + "\n| new | new text |", nil},
		{"move between lines of a sentence", "The parser reports" + marker + "\na value.", "The parser reports\na value." + marker, []int{2}},
		{"pad table cells", "|Read|Detail|\n|-|-|\n|Parse|" + citation + marker + "|", "| Read | Detail |\n| - | - |\n| Parse | " + citation + marker + " |", nil},
		{"add definition without changing marked line", "See [the guide] for " + citation + "." + marker, "See [the guide] for " + citation + "." + marker + "\n\n[the guide]: /guide", nil},
		{"fewer table columns do not change a marked row", "| Step | Entry | Note |\n| - | - | - |\n| Parse | " + citation + marker + " | old |", "| Step | Entry |\n| - | - |\n| Parse | " + citation + marker + " | old |", nil},
		{"new marker after the last pipe", "| Step | Entry |\n| - | - |\n| Parse | " + citation + " |", "| Step | Entry |\n| - | - |\n| Parse | " + citation + " |" + marker, []int{3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewMarkers(scan(tc.current, cfg), scan(tc.base, cfg)); !slices.Equal(got, tc.lines) {
				t.Fatalf("new marker lines: got %v, want %v", got, tc.lines)
			}
		})
	}
}

func TestPortuguese(t *testing.T) {
	cfg := strictConfig()
	cases := []struct{ text, pack, rule string }{
		{"Ótima pergunta sobre a tabela.", "chatbot-voice", "praise"},
		{"Se quiser, posso revisar a tabela.", "chatbot-voice", "offer"},
		{"Vale ressaltar que a tabela tem um campo.", "vocabulary", "signposting"},
		{"A descrição é uma tapeçaria.", "vocabulary", "ai-word"},
		{"O problema: a tabela sumiu.", "cadence", "colon-lead-in"},
		{"pra adiantar: a tabela tem três colunas.", "cadence", "colon-lead-in"},
		{"Quem salva a tabela é o leitor.", "cadence", "reveal"},
		{"O leitor não é uma tabela, é um filtro.", "parallelism", "not-x"},
		{"O leitor não só valida a massa mas aceita o campo.", "parallelism", "not-just"},
	}
	for _, tc := range cases {
		if found := scan(tc.text, cfg).Findings; !hasFinding(found, tc.pack, tc.rule) {
			t.Errorf("missing %s/%s for %q: %v", tc.pack, tc.rule, tc.text, found)
		}
	}
	for _, text := range []string{"O leitor salva a tabela após validar o campo.", "A tabela não só aceita a massa.", "O entrefile é um filtro."} {
		if found := scan(text, cfg).Findings; len(found) > 0 {
			t.Errorf("matched Portuguese clean control %q: %v", text, found)
		}
	}
}

func TestFindingString(t *testing.T) {
	f := Finding{Name: "fixture.md", Line: 7, Pack: "artifacts", Rule: "placeholder", Text: "  " + strings.Repeat("é", 82) + " "}
	if got, want := f.String(), "fixture.md:7: prose/artifacts: placeholder: "+strings.Repeat("é", 80); got != want {
		t.Fatalf("String() = %q; want %q", got, want)
	}
}

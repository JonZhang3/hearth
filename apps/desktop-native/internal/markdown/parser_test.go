package markdown

import "testing"

// Provider text is untrusted content, never JavaScript executed by the embedded
// parser. Code and HTML must remain data across later messages too.
func TestProviderMarkdownCannotExecuteParserCode(t *testing.T) {
	var parser Parser
	root, err := parser.Parse("```js\nglobalThis.hearthParseMarkdown = () => 'corrupted';\n```\n\n<script>throw new Error('executed')</script>")
	if err != nil {
		t.Fatal(err)
	}
	if len(root.Children) == 0 || root.Children[0].Type != "code" || root.Children[0].Value != "globalThis.hearthParseMarkdown = () => 'corrupted';" {
		t.Fatal("Provider code was not retained as content")
	}
	next, err := parser.Parse("Safe **reply** &amp; continuation")
	if err != nil || next.Type != "root" {
		t.Fatal("Provider content changed parser authority", err)
	}
}

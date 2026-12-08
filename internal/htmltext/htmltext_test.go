package htmltext

import "testing"

func TestText(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"inline tags", "<p>Live <b>show</b></p>", "Live show"},
		{"paragraphs", "<p>One.</p><p>Two &amp; three.</p>", "One.\n\nTwo & three."},
		{"line breaks", "Title: X<br>Director: Y<br/>Cast: Z", "Title: X\nDirector: Y\nCast: Z"},
		{"divs and headings", "<h1>Naza</h1><div>Genre: Documentar</div><div>Year: 2026</div>", "Naza\nGenre: Documentar\nYear: 2026"},
		{"list items", "<ul><li>Bilete</li><li>Acces</li></ul>", "• Bilete\n• Acces"},
		{"script dropped", "<p>Text</p><script>var x = 1;</script>", "Text"},
		{"spaces collapsed, blank lines capped", "  a   b \n\n\n\n  c  ", "a b\n\nc"},
		{"plain text keeps its lines", "Line one\nLine two", "Line one\nLine two"},
		{"nbsp", "a&nbsp;b", "a b"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := Text(c.in); got != c.want {
			t.Errorf("%s: Text(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

package telegram

import "testing"

func TestToTelegramHTML(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"inline styles", "<p>Hi <strong>Ana</strong>, <em>see</em> <u>this</u> <s>old</s></p>", "Hi <b>Ana</b>, <i>see</i> <u>this</u> <s>old</s>"},
		{"paragraphs and breaks", "<p>one</p><p>two<br>three</p>", "one\n\ntwo\nthree"},
		{"links", `<p><a href="https://example.com/a?b=1&amp;c=2">docs</a> <a href="javascript:alert(1)">bad</a></p>`, `<a href="https://example.com/a?b=1&amp;c=2">docs</a> bad`},
		{"lists", "<ul><li>a</li><li>b</li></ul><ol><li>x</li></ol>", "• a\n• b\n\n1. x"},
		{"code", "<pre><code>if a &lt; b {\n  x()\n}</code></pre>", "<pre><code>if a &lt; b {\n  x()\n}</code></pre>"},
		{"unknown tags and escaping", `<p><span style="color:red">5 &gt; 3 &amp; <i>ok</i></span><img src="x"></p>`, "5 &gt; 3 &amp; <i>ok</i>"},
		{"headings", "<h2>Title</h2><p>body</p>", "<b>Title</b>\n\nbody"},
		{"quote", "<blockquote>said</blockquote>", "<blockquote>said</blockquote>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := toTelegramHTML(tc.in); got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
	if _, n := toTelegramHTML("<p><b>ñandú</b> &amp;</p>"); n < 7 || n > 9 {
		t.Fatalf("text length = %d", n)
	}
}

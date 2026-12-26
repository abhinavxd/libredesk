package stringutil

import (
	"fmt"
	"strings"
	"testing"
)

func TestHTML2Text(t *testing.T) {
	tests := []struct {
		name string
		html string
		want string
	}{
		{
			name: "accented entities and formatting",
			html: `<div dir="ltr">Ol&aacute;, tudo bem? Segue o relat&oacute;rio.<br><br>Abra&ccedil;os,<br><b>Jo&atilde;o</b></div>`,
			want: "Olá, tudo bem? Segue o relatório.\n\nAbraços,\nJoão",
		},
		{
			name: "bold label and linked address",
			html: `<p>Your request: <strong>Status:</strong> Sent. Contact <b><a href="mailto:help@example.test">help@example.test</a></b>. Please check.</p>`,
			want: "Your request: Status: Sent. Contact help@example.test. Please check.",
		},
		{
			name: "bold links keep only the label in either nesting order",
			html: `<p>See <strong><a href="/guide">Guide</a></strong> or <a href="/help"><b>Help</b></a>.</p>`,
			want: "See Guide or Help.",
		},
		{
			name: "nested bold preserves punctuation",
			html: `<p>A <B>bold <strong>word.</strong></B> Next.</p>`,
			want: "A bold word. Next.",
		},
		{
			name: "heading keeps its emphasis and separator",
			html: "\uFEFF<h2><strong>Title</strong></h2><p>Read <b>this</b>.</p>",
			want: "*Title*.\n\nRead this.",
		},
		{
			name: "links dropped",
			html: `<p>Hello,</p><p>See the <a href="https://example.com/inv/42?a=1&amp;b=2">invoice</a> or mail <a href="mailto:billing@example.com">billing</a>.</p>`,
			want: "Hello,\n\nSee the invoice or mail billing.",
		},
		{
			name: "lists",
			html: `<ul><li>First</li><li>Second</li></ul><ol><li>One</li><li>Two</li></ol>`,
			want: "First\nSecond\n\nOne\nTwo",
		},
		{
			name: "table flattened",
			html: `<table><tr><th>Plan</th><th>Price</th></tr><tr><td>Pro</td><td>&euro;29</td></tr></table>`,
			want: "Plan Price Pro €29",
		},
		{
			name: "entities and nbsp",
			html: `<p>&nbsp;spaced&nbsp;&amp; entities &lt;x&gt; &quot;q&quot;</p>`,
			want: "spaced & entities <x> \"q\"",
		},
		{
			name: "multilingual with hidden preheader",
			html: `<div style="display:none">preheader hidden</div><div>visible 您好 مرحبا שלום Grüße</div>`,
			want: "preheader hidden\nvisible 您好 مرحبا שלום Grüße",
		},
		{
			name: "script and style stripped",
			html: `<p>a<br>b</p><script>alert(1)</script><style>.c{}</style><p>after</p>`,
			want: "a\nb\n\nafter",
		},
		{
			name: "images dropped",
			html: `<img src="cid:logo" alt="Logo"><img src="https://x/y.png">text after images`,
			want: "text after images",
		},
		{
			name: "malformed nesting",
			html: `<div>unclosed <b>bold <i>both</b> italic?</i> end`,
			want: "unclosed bold both italic? end",
		},
		{
			name: "linked image keeps alt",
			html: `<a href="https://x.io"><img src="cid:1" alt="Banner"></a>`,
			want: "Banner",
		},
		{
			name: "blockquote flattened",
			html: `<blockquote>quoted line</blockquote>after quote`,
			want: "quoted line\n\nafter quote",
		},
		{
			name: "plain text passthrough",
			html: `plain text, no html at all`,
			want: "plain text, no html at all",
		},
		{
			name: "empty input",
			html: ``,
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HTML2Text(tt.html); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHTML2TextRealEmails(t *testing.T) {
	for _, tt := range []struct {
		name, html, text, links, noQuotes string
	}{
		{
			name:     "outlook desktop",
			html:     `<html xmlns:o="urn:schemas-microsoft-com:office:office"><head><style><!-- p.MsoNormal {margin:0cm} --></style></head><body lang="EN-GB" link="#0563C1"><!--[if mso]><table><tr><td><![endif]--><div class="WordSection1"><p class="MsoNormal"><span style="font-size:11.0pt">Hi team,<o:p></o:p></span></p><p class="MsoNormal"><o:p>&nbsp;</o:p></p><p class="MsoNormal">Order <b><span style="color:red">4821</span></b> is <i>still</i> missing.<o:p></o:p></p><p class="MsoNormal"><b><font size="2" color="navy" face="Arial">Sam Lee</font></b><br><a href="mailto:sam@example.com"><u>Email me</u></a></p></div><hr><div id="divRplyFwdMsg"><b>From:</b> Support</div><div>Old message</div></body></html>`,
			text:     "Hi team,\n\nOrder 4821 is still missing.\n\nSam Lee\nEmail me\n\nFrom: Support\nOld message",
			links:    "Hi team,\n\nOrder *4821* is still missing.\n\n*Sam Lee*\n[Email me](mailto:sam@example.com)\n\n*From:* Support\nOld message",
			noQuotes: "Hi team,\n\nOrder *4821* is still missing.\n\n*Sam Lee*\n[Email me](mailto:sam@example.com)",
		},
		{
			name:     "gmail formatting",
			html:     `<div dir="ltr">Hi <b>Sam</b>,<div><br></div><div>Please <u>check</u> the <a href="https://example.com/track?id=1&amp;x=2"><b>tracking page</b></a>, then run <code>make</code>.</div><ul><li>One <i>two</i></li><li><s>Three</s></li></ul></div><br><div class="gmail_quote gmail_quote_container"><div class="gmail_attr">On Mon, Support wrote:<br></div><blockquote class="gmail_quote"><div>Old message</div></blockquote></div>`,
			text:     "Hi Sam ,\n\nPlease check the tracking page , then run make.\n\nOne two\nThree\n\nOn Mon, Support wrote:\n\nOld message",
			links:    "Hi *Sam* ,\n\nPlease check the [tracking page](https://example.com/track?id=1&x=2), then run make.\n\n* One two\n* Three\n\nOn Mon, Support wrote:\n\n> \n> Old message\n>",
			noQuotes: "Hi *Sam* ,\n\nPlease check the [tracking page](https://example.com/track?id=1&x=2), then run make.\n\n* One two\n* Three",
		},
		{
			name:     "newsletter",
			html:     `<body><span style="display:none">Your order shipped</span><table width="100%"><tr><td align="center"><table width="600"><tr><td><a href="https://example.com"><img src="cid:logo" alt="Example store"></a></td></tr><tr><td><h1><font color="#111">Order shipped</font></h1><p>Hello <strong>Sam</strong>, it arrives <em>Friday</em>.</p><a href="https://example.com/t/1" style="padding:8px"><span><font color="white">Track order</font></span></a></td></tr></table></td></tr><tr><td><small>No more emails? <a href="https://example.com/u">Unsubscribe</a></small></td></tr></table></body>`,
			text:     "Your order shipped\n\nExample store Order shipped.\n\nHello Sam , it arrives Friday.\n\nTrack order\n\nNo more emails? Unsubscribe",
			links:    "Your order shipped\n\n[Example store](https://example.com)\n\n*************\nOrder shipped\n*************\n\nHello *Sam* , it arrives Friday.\n\n[Track order](https://example.com/t/1)\n\nNo more emails? [Unsubscribe](https://example.com/u)",
			noQuotes: "Your order shipped\n\n[Example store](https://example.com)\n\n*************\nOrder shipped\n*************\n\nHello *Sam* , it arrives Friday.\n\n[Track order](https://example.com/t/1)\n\nNo more emails? [Unsubscribe](https://example.com/u)",
		},
		{
			name:     "old html",
			html:     `<HTML><BODY BGCOLOR=white><CENTER><FONT SIZE=4 COLOR=blue><B>Invoice 77</B></FONT></CENTER><P>Dear customer,<P>Please pay <FONT COLOR=red><B>$20</B></FONT> by <U>1 May</U>.<UL><LI>Card<LI><A HREF=https://example.com/pay>Bank</A></UL><TT>REF-77</TT><BR>Thanks</BODY></HTML>`,
			text:     "Invoice 77\n\nDear customer,\n\nPlease pay $20 by 1 May.\n\nCard\nBank\n\nREF-77\nThanks",
			links:    "*Invoice 77*\n\nDear customer,\n\nPlease pay *$20* by 1 May.\n\n* Card\n* [Bank](https://example.com/pay)\n\nREF-77\nThanks",
			noQuotes: "*Invoice 77*\n\nDear customer,\n\nPlease pay *$20* by 1 May.\n\n* Card\n* [Bank](https://example.com/pay)\n\nREF-77\nThanks",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := HTML2Text(tt.html); got != tt.text {
				t.Errorf("text: got %q, want %q", got, tt.text)
			}
			if got := HTML2TextMarkdownLinks(tt.html); got != tt.links {
				t.Errorf("links: got %q, want %q", got, tt.links)
			}
			if got := HTML2TextNoQuotes(tt.html); got != tt.noQuotes {
				t.Errorf("no quotes: got %q, want %q", got, tt.noQuotes)
			}
		})
	}
}

func TestHTML2TextUnclosedTagsStaySmall(t *testing.T) {
	// html.Parse limits identical tags, so each one needs its own attribute to be repeated in every paragraph.
	unclosed := "<p>"
	for i := range 500 {
		unclosed += fmt.Sprintf("<b a=%d>", i)
	}
	// A new link closes the last one through at most 8 levels, so a link with 9 divs inside stays open.
	hiddenLinks := "<div>"
	for i := range 100 {
		hiddenLinks += fmt.Sprintf("<a href=%d>%s<a>%s", i, strings.Repeat("<div>", 9), strings.Repeat("</div>", 9))
	}
	for _, content := range []string{
		unclosed + strings.Repeat("<p>x", 20000),
		hiddenLinks + "</div>" + strings.Repeat("<p>x", 20000),
		strings.Repeat("<h1>x", 20000),
		strings.Repeat("<div><blockquote>x</div>", 20000),
		"<div><blockquote>" + strings.Repeat("<blockquote>x</blockquote>", 20000),
		"<p><a href=" + strings.Repeat("y", 20000) + ">" + strings.Repeat("<p>x", 20000),
		strings.Repeat("<blockquote>", 400) + strings.Repeat("x<br>", 20000),
		strings.Repeat("<h1><div>", 200) + strings.Repeat("x ", 20000),
		"<p><a href=#" + strings.Repeat("y", 20000) + ">" + strings.Repeat("<p>x", 20000),
	} {
		if words := strings.Count(HTML2Text(content), "x"); words != 20000 {
			t.Errorf("%.20s: kept %d of 20000 words", content, words)
		}
		doc, err := parseHTML(content)
		if err != nil {
			t.Fatal(err)
		}
		nodes := 0
		for range doc.Descendants() {
			nodes++
		}
		if nodes > 200000 {
			t.Errorf("%.20s: parsed into %d elements", content, nodes)
		}
		for _, convert := range []func(string) string{HTML2Text, HTML2TextMarkdownLinks, HTML2TextNoQuotes} {
			if got := convert(content); len(got) > 4*len(content) {
				t.Errorf("%.20s: %d bytes became %d", content, len(content), len(got))
			}
		}
	}
}

func TestHTML2TextMissingEndTags(t *testing.T) {
	for content, want := range map[string]string{
		`<ul><li>One<li>Two</ul><p>a<p>b`:                                        "One\nTwo\n\na\n\nb",
		`<table><tr><td>a<td>b<tr><td>c</table>d`:                                "a b c\n\nd",
		"\ufeff<p>Hi</p>":                                                        "Hi",
		`Order: 1</br>Name: Sam`:                                                 "Order: 1\nName: Sam",
		`<body><noscript>AT&T</noscript>`:                                        "AT&T",
		`<font><a href="https://x.io"><img alt="Track order"></font></a>`:        "Track order",
		`<div><font><div>Hi</div></font></div><div>Bye</div>`:                    "Hi\nBye",
		`<font><a href="https://x.io"><img alt="Logo"></font><div>Help</div>`:    "Logo\nHelp",
		`<p><b><font>Hi</p></font></b><p>Bye</p>`:                                "Hi\n\nBye",
		`<body><iframe>a < b</iframe>`:                                           "a < b",
		`Hi<svg><title/></svg><p>Order</p>`:                                      "Hi\n\nOrder",
		`<svg><svg></svg><title/></svg><p>Order`:                                 "Order",
		`Hello</p>World`:                                                         "Hello\n\nWorld",
		`foot</span>note</li>s`:                                                  "footnotes",
		`<p>Intro<li>Item`:                                                       "Intro\n\nItem",
		"A<br><pre>\nB</pre>":                                                    "A\nB",
		`<h1>Title</h2><p>See <b>this</b></p>`:                                   "Title.\n\nSee this",
		`<head><style>.c{}</style><body><p>Hi`:                                   "Hi",
		`<table><tr><td><table><tr><td>in</table></td><td>out</td></tr></table>`: "in\n\nout",
	} {
		if got := HTML2Text(content); got != want {
			t.Errorf("%s: got %q, want %q", content, got, want)
		}
	}
}

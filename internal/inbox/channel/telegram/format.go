package telegram

import (
	"html"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Inline tags the Bot API accepts with parse_mode HTML, mapped to the name sent.
var telegramTags = map[atom.Atom]string{
	atom.B: "b", atom.Strong: "b",
	atom.I: "i", atom.Em: "i",
	atom.U: "u", atom.Ins: "u",
	atom.S: "s", atom.Strike: "s", atom.Del: "s",
	atom.Code:       "code",
	atom.Pre:        "pre",
	atom.Blockquote: "blockquote",
}

// toTelegramHTML turns the editor's HTML into the subset of HTML the Bot API renders
// (bold, italic, underline, strikethrough, links, code, quotes), with paragraphs, line breaks
// and list items as new lines. Everything else is reduced to its escaped text. It returns the
// formatted message and how many characters of text Telegram counts towards its limit.
func toTelegramHTML(content string) (string, int) {
	doc, err := xhtml.Parse(strings.NewReader(content))
	if err != nil {
		text := html.EscapeString(content)
		return text, utf8.RuneCountInString(content)
	}
	f := &formatter{}
	f.walk(doc, 0)
	out := strings.TrimSpace(collapseBlankLines(f.b.String()))
	return out, f.textLen
}

type formatter struct {
	b       strings.Builder
	textLen int
	inPre   bool
}

func (f *formatter) text(s string) {
	f.b.WriteString(html.EscapeString(s))
	f.textLen += utf8.RuneCountInString(s)
}

func (f *formatter) newline() {
	f.b.WriteByte('\n')
	f.textLen++
}

func (f *formatter) walk(n *xhtml.Node, listDepth int) {
	switch n.Type {
	case xhtml.TextNode:
		s := n.Data
		if !f.inPre {
			s = strings.Join(strings.Fields(strings.ReplaceAll(s, " ", " ")), " ")
			if s == "" && strings.TrimSpace(n.Data) == "" && n.Data != "" {
				s = " "
			} else if s != "" {
				if strings.HasPrefix(n.Data, " ") {
					s = " " + s
				}
				if strings.HasSuffix(n.Data, " ") {
					s += " "
				}
			}
		}
		f.text(s)
		return
	case xhtml.ElementNode:
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f.walk(c, listDepth)
		}
		return
	}

	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Head:
		return
	case atom.Br:
		f.newline()
		return
	case atom.Img:
		return
	case atom.A:
		href := attr(n, "href")
		if u, err := url.Parse(href); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "mailto" || u.Scheme == "tg") {
			f.b.WriteString(`<a href="` + html.EscapeString(href) + `">`)
			f.children(n, listDepth)
			f.b.WriteString("</a>")
			return
		}
		f.children(n, listDepth)
		return
	case atom.Ul, atom.Ol:
		f.newline()
		i := 0
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != xhtml.ElementNode || c.DataAtom != atom.Li {
				continue
			}
			i++
			f.text(strings.Repeat("  ", listDepth))
			if n.DataAtom == atom.Ol {
				f.text(strconv.Itoa(i) + ". ")
			} else {
				f.text("• ")
			}
			f.children(c, listDepth+1)
			f.newline()
		}
		return
	case atom.P, atom.Div, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Tr:
		heading := isHeading(n.DataAtom)
		if heading {
			f.b.WriteString("<b>")
		}
		f.children(n, listDepth)
		if heading {
			f.b.WriteString("</b>")
		}
		f.newline()
		f.newline()
		return
	}

	tag, ok := telegramTags[n.DataAtom]
	if !ok {
		f.children(n, listDepth)
		return
	}
	if tag == "pre" {
		f.inPre = true
		defer func() { f.inPre = false }()
	}
	f.b.WriteString("<" + tag + ">")
	f.children(n, listDepth)
	f.b.WriteString("</" + tag + ">")
	if tag == "pre" || tag == "blockquote" {
		f.newline()
	}
}

func (f *formatter) children(n *xhtml.Node, listDepth int) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		f.walk(c, listDepth)
	}
}

func isHeading(a atom.Atom) bool {
	switch a {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		return true
	}
	return false
}

func attr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// collapseBlankLines keeps at most one empty line between paragraphs and trims line ends.
func collapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	blank := 0
	for _, l := range lines {
		l = strings.TrimRight(l, " ")
		if strings.TrimSpace(l) == "" {
			blank++
			if blank > 1 {
				continue
			}
			l = ""
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

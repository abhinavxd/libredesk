package stringutil

import (
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	// styleTags only change how text looks, so the text conversion ignores them.
	styleTags   = []atom.Atom{atom.Big, atom.Code, atom.Em, atom.Font, atom.I, atom.Nobr, atom.S, atom.Small, atom.Strike, atom.Tt, atom.U}
	headingTags = []atom.Atom{atom.H1, atom.H2, atom.H3}
	// rawTextTags hold text that html.Parse does not unescape.
	rawTextTags = []atom.Atom{atom.Iframe, atom.Noembed, atom.Noframes, atom.Noscript, atom.Plaintext, atom.Xmp}
	// linkScopeTags end the repetition of links opened inside them.
	linkScopeTags = []atom.Atom{atom.Applet, atom.Caption, atom.Marquee, atom.Object, atom.Td, atom.Template, atom.Th}
)

// parseHTML parses untrusted HTML for text conversion, with memory use that follows the size of the input.
func parseHTML(content string) (*html.Node, error) {
	doc, err := html.Parse(strings.NewReader(limitRepeatedTags(strings.TrimPrefix(content, "\ufeff"))))
	if err != nil {
		return nil, err
	}
	maxRepeated := 2 * len(content)
	restoreLinks(doc, "" /* href */, &maxRepeated)
	flattenNested(doc, false, false, false)
	return doc, nil
}

// limitRepeatedTags makes all links, all bold tags and all style tags identical, because html.Parse repeats every different unclosed one in each paragraph and at most 3 identical ones.
func limitRepeatedTags(content string) string {
	var out strings.Builder
	embedded := 0
	tokens := html.NewTokenizer(strings.NewReader(content))
	for tokens.Next() != html.ErrorToken {
		token := tokens.Token()
		switch {
		case slices.Contains(styleTags, token.DataAtom):
			token.Data, token.Attr = "i", nil
		case token.DataAtom == atom.B, token.DataAtom == atom.Strong:
			token.Data, token.Attr = "b", nil
		case token.DataAtom == atom.A && token.Type != html.EndTagToken:
			// The address moves to a <track>, which is never repeated. restoreLinks puts it back.
			out.WriteString("<a>")
			token.Type, token.Data = html.SelfClosingTagToken, "track"
		case token.DataAtom == atom.Html, token.DataAtom == atom.Body:
			// html.Parse merges the attributes of repeated tags, which takes quadratic time.
			token.Attr = nil
		case (token.DataAtom == atom.Svg || token.DataAtom == atom.Math) && token.Type == html.StartTagToken:
			embedded++
		case (token.DataAtom == atom.Svg || token.DataAtom == atom.Math) && token.Type == html.EndTagToken:
			embedded = max(embedded-1, 0)
		}
		tokens.AllowCDATA(embedded > 0)
		if embedded > 0 {
			// Tags such as <title/> are ordinary tags inside an SVG or a formula.
			tokens.NextIsNotRawText()
		}
		out.WriteString(token.String())
	}
	return out.String()
}

// restoreLinks gives links their address back and returns the last one. A link repeated by html.Parse gets the last address before it, up to maxRepeated bytes in all.
func restoreLinks(n *html.Node, href string, maxRepeated *int) string {
	outer := href
	switch {
	case n.DataAtom != atom.A:
	case n.FirstChild != nil && n.FirstChild.DataAtom == atom.Track:
		n.Attr = n.FirstChild.Attr
		n.RemoveChild(n.FirstChild)
		href = attrValue(n, "href")
	case *maxRepeated >= len(href):
		*maxRepeated -= len(href)
		n.Attr = []html.Attribute{{Key: "href", Val: href}}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		href = restoreLinks(c, href, maxRepeated)
	}
	if slices.Contains(linkScopeTags, n.DataAtom) {
		return outer
	}
	return href
}

// flattenNested keeps only the outer one of nested bold tags, headings and quotes, because html2text repeats their text or line prefix once per level.
func flattenNested(n *html.Node, inBold, inHeading, inQuote bool) {
	bold, heading, quote := n.DataAtom == atom.B, slices.Contains(headingTags, n.DataAtom), n.DataAtom == atom.Blockquote
	switch {
	case bold && inBold:
		n.DataAtom, n.Data = atom.Span, "span"
	case heading && inHeading, quote && inQuote:
		n.DataAtom, n.Data = atom.Div, "div"
	case n.Type == html.TextNode && slices.Contains(rawTextTags, n.Parent.DataAtom):
		n.Data = html.UnescapeString(n.Data)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		flattenNested(c, inBold || bold, inHeading || heading, inQuote || quote)
	}
}

// stripInlineBold keeps html2text from adding periods after bold text outside headings, which render as Markdown.
func stripInlineBold(n *html.Node) {
	if slices.Contains(headingTags, n.DataAtom) {
		return
	}
	if n.DataAtom == atom.B {
		n.DataAtom, n.Data = atom.Span, "span"
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		stripInlineBold(c)
	}
}

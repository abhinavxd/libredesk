package stringutil

import (
	"strings"

	"github.com/inbucket/html2text"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// HTML2TextMarkdownLinks preserves link destinations and image descriptions in plain text.
func HTML2TextMarkdownLinks(htmlContent string) string {
	if doc, err := html.Parse(strings.NewReader(htmlContent)); err == nil {
		inlineImageDescriptions(doc)
		inlineAnchorMarkdown(doc)
		var b strings.Builder
		if err := html.Render(&b, doc); err == nil {
			htmlContent = b.String()
		}
	}
	return htmlToText(htmlContent, html2text.Options{})
}

// unwrapBold turns <b> and <strong> into <span>, since html2text ends bold text with a "." in TextOnly mode.
func unwrapBold(htmlContent string) string {
	doc, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return htmlContent
	}
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && (n.DataAtom == atom.B || n.DataAtom == atom.Strong) {
			n.Data, n.DataAtom = "span", atom.Span
		}
	}
	var b strings.Builder
	if err := html.Render(&b, doc); err != nil {
		return htmlContent
	}
	return b.String()
}

func inlineImageDescriptions(n *html.Node) {
	var next *html.Node
	for child := n.FirstChild; child != nil; child = next {
		next = child.NextSibling
		if child.Type == html.ElementNode && child.Data == "img" {
			text := strings.TrimSpace(attrValue(child, "alt"))
			if text == "" {
				text = "[Image]"
			}
			n.InsertBefore(&html.Node{Type: html.TextNode, Data: text}, child)
			n.RemoveChild(child)
			continue
		}
		inlineImageDescriptions(child)
	}
}

func inlineAnchorMarkdown(n *html.Node) {
	var next *html.Node
	for child := n.FirstChild; child != nil; child = next {
		next = child.NextSibling
		if child.Type == html.ElementNode && child.Data == "a" {
			link := markdownLink(nodeText(child), strings.TrimSpace(attrValue(child, "href")))
			if link != "" {
				n.InsertBefore(&html.Node{Type: html.TextNode, Data: link}, child)
				n.RemoveChild(child)
				continue
			}
		}
		inlineAnchorMarkdown(child)
	}
}

// markdownLink returns "" when the anchor is not worth rewriting, leaving it to the text conversion.
func markdownLink(text, href string) string {
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "cid:") {
		return ""
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" || text == href {
		return href
	}
	if strings.ContainsAny(href, " ()") {
		href = "<" + href + ">"
	}
	return "[" + strings.NewReplacer("[", `\[`, "]", `\]`).Replace(text) + "](" + href + ")"
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// Package article works on the stored text of articles, which is sanitised
// HTML.
package article

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Contents says what is in the text of an article.
type Contents struct {
	// Length counts the UTF-16 units of the text without its markup, like
	// textContent.length in a browser.
	Length int
	Words  int
	// Images holds the addresses of the images, each once.
	Images []string
}

// Image is a stored copy of an image. Width and Height are 0 if unknown.
type Image struct {
	Path          string
	Width, Height int
}

// Examine returns what is in the text of an article.
func Examine(content string) (Contents, error) {
	nodes, err := parse(content)
	if err != nil {
		return Contents{}, err
	}
	var contents Contents
	var text strings.Builder
	seen := map[string]bool{}
	for _, root := range nodes {
		for node := range withDescendants(root) {
			switch {
			case node.Type == html.TextNode:
				text.WriteString(node.Data)
			case isBlock(node):
				// Words of neighbouring blocks are not one word. This is not
				// part of the length.
				contents.Words += len(strings.Fields(text.String()))
				contents.Length += utf16Length(text.String())
				text.Reset()
			case node.DataAtom == atom.Img:
				address := attribute(node, "src")
				if isWebAddress(address) && !seen[address] {
					seen[address] = true
					contents.Images = append(contents.Images, address)
				}
			}
		}
	}
	contents.Words += len(strings.Fields(text.String()))
	contents.Length += utf16Length(text.String())
	return contents, nil
}

// WithStoredImages returns the text with its images replaced by the stored
// copies, which are given by their original address. An image without a copy
// becomes a note. That is not text, so places in the text stay the same.
func WithStoredImages(content string, images map[string]Image) (string, error) {
	nodes, err := parse(content)
	if err != nil {
		return "", err
	}
	for _, root := range nodes {
		for node := range withDescendants(root) {
			if node.Type != html.ElementNode || node.DataAtom != atom.Img {
				continue
			}
			if image, ok := images[attribute(node, "src")]; ok {
				setAttribute(node, "src", image.Path)
				if image.Width > 0 && image.Height > 0 {
					// The browser reserves the space, so the text does not move
					// when the image arrives.
					setAttribute(node, "width", strconv.Itoa(image.Width))
					setAttribute(node, "height", strconv.Itoa(image.Height))
					setAttribute(node, "loading", "lazy")
				}
				continue
			}
			label := "Image not available"
			if alt := strings.TrimSpace(attribute(node, "alt")); alt != "" {
				label += ": " + alt
			}
			node.DataAtom, node.Data = atom.Span, "span"
			node.Attr = []html.Attribute{
				{Key: "class", Val: "missing-image"},
				{Key: "role", Val: "img"},
				{Key: "aria-label", Val: label},
			}
		}
	}
	var result strings.Builder
	for _, node := range nodes {
		if err := html.Render(&result, node); err != nil {
			return "", err
		}
	}
	return result.String(), nil
}

func parse(content string) ([]*html.Node, error) {
	return html.ParseFragment(strings.NewReader(content), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
}

// withDescendants yields a node and everything below it, in document order.
func withDescendants(root *html.Node) func(yield func(*html.Node) bool) {
	return func(yield func(*html.Node) bool) {
		if !yield(root) {
			return
		}
		for node := range root.Descendants() {
			if !yield(node) {
				return
			}
		}
	}
}

func isBlock(node *html.Node) bool {
	switch node.DataAtom {
	case atom.P, atom.Div, atom.Br, atom.Li, atom.Pre, atom.Blockquote, atom.Tr, atom.Td, atom.Th,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Dt, atom.Dd, atom.Figcaption:
		return true
	}
	return false
}

func isWebAddress(address string) bool {
	return strings.HasPrefix(address, "https://") || strings.HasPrefix(address, "http://")
}

func utf16Length(text string) int {
	length := 0
	for _, r := range text {
		length++
		if r > 0xFFFF {
			length++
		}
	}
	return length
}

func attribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func setAttribute(node *html.Node, key, value string) {
	for i := range node.Attr {
		if node.Attr[i].Key == key {
			node.Attr[i].Val = value
			return
		}
	}
	node.Attr = append(node.Attr, html.Attribute{Key: key, Val: value})
}

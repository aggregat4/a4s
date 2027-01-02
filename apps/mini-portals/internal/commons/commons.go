// Package commons reads and writes the addresses of Wikimedia Commons'
// categories.
package commons

import (
	"net/url"
	"strings"
)

const categoryPrefix = "/wiki/Category:"

// CategoryURL is the address of a category, by its name without the
// "Category:" in front.
func CategoryURL(name string) string {
	u := url.URL{Scheme: "https", Host: "commons.wikimedia.org", Path: categoryPrefix + strings.ReplaceAll(name, " ", "_")}
	return u.String()
}

// CategoryName finds the name of a category in its address.
func CategoryName(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Host != "commons.wikimedia.org" && u.Host != "commons.m.wikimedia.org") {
		return "", false
	}
	name, ok := strings.CutPrefix(u.Path, categoryPrefix)
	return strings.ReplaceAll(name, "_", " "), ok && name != ""
}

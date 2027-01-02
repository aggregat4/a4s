package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Lookup is the web search that curators are linked to while they review
// entries. It only makes links: the portal itself never asks it anything.
type Lookup struct {
	// Name is what the links call it, such as "Google"; the address's host
	// unless set.
	Name string `json:"name"`
	// URL is an OpenSearch URL template, such as
	// https://www.google.com/search?q={searchTerms}. Its optional
	// parameters, such as {startPage?}, are left empty.
	URL string `json:"url"`
	// Subject is searched for together with an entry's title; the portal's
	// title unless set.
	Subject string `json:"subject"`
}

const searchTerms = "{searchTerms}"

var optionalParameter = regexp.MustCompile(`\{[^{}]*\?\}`)

// complete checks the lookup and fills in what was not set.
func (l *Lookup) complete(title string) error {
	l.URL = strings.ReplaceAll(l.URL, "{searchTerms?}", searchTerms)
	l.URL = optionalParameter.ReplaceAllLiteralString(l.URL, "")
	if !strings.Contains(l.URL, searchTerms) {
		return errors.New("lookup.url needs {searchTerms} where the search goes")
	}
	example := strings.ReplaceAll(l.URL, searchTerms, "x")
	if strings.ContainsAny(example, "{}") {
		return fmt.Errorf("lookup.url %q has a parameter other than {searchTerms} that is not optional", l.URL)
	}
	u, err := url.Parse(example)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || !strings.HasPrefix(l.URL, u.Scheme+"://"+u.Host) {
		return fmt.Errorf("lookup.url %q is not a web address", l.URL)
	}
	if l.Name = strings.TrimSpace(l.Name); l.Name == "" {
		l.Name = strings.TrimPrefix(u.Hostname(), "www.")
	}
	if l.Subject = strings.TrimSpace(l.Subject); l.Subject == "" {
		l.Subject = title
	}
	return nil
}

// Address is where the search for an entry is.
func (l *Lookup) Address(title string) string {
	// %20 rather than +, which means a space only in a query.
	terms := strings.ReplaceAll(url.QueryEscape(title+" "+l.Subject), "+", "%20")
	return strings.ReplaceAll(l.URL, searchTerms, terms)
}

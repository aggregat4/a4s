// Package openverse finds openly licensed pictures with Openverse
// (https://openverse.org), which indexes Flickr, Wikimedia Commons and
// others. Its terms (https://docs.openverse.org/terms_of_service.html) ask
// for registered use within its rate limits, and for a note on the site that
// it was made with Openverse, which the public pages' footer has.
package openverse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

// Picture is a picture Openverse knows of. Openverse does not vouch for the
// licence: it is what the picture's page said when it was indexed.
type Picture struct {
	Title   string
	Creator string
	// Source is the site the picture is on, such as "flickr".
	Source string
	// Licence is Openverse's short name of it, such as "by-sa".
	Licence        string
	LicenceVersion string
	LicenceURL     string
	// Page is the picture's page on its site, and File the picture.
	Page   string
	File   string
	Width  int
	Height int
	Tags   []string
}

// LicenceName is the licence's usual name, such as "CC BY-SA 2.0".
func (p Picture) LicenceName() string {
	switch p.Licence {
	case "pdm":
		return "Public Domain Mark " + p.LicenceVersion
	case "cc0":
		return "CC0 " + p.LicenceVersion
	}
	return strings.TrimSpace("CC " + strings.ToUpper(p.Licence) + " " + p.LicenceVersion)
}

// Options configure a Client.
type Options struct {
	// Endpoint is the API's address, such as https://api.openverse.org/v1.
	Endpoint     string
	ClientID     string
	ClientSecret string
	UserAgent    string
	// Interval is the pause between requests.
	Interval time.Duration
}

// Client asks Openverse's API. It is for one goroutine at a time.
type Client struct {
	options Options
	api     *webapi.Client
	token   string
	expires time.Time
}

// New returns a Client.
func New(options Options) (*Client, error) {
	if options.ClientID == "" || options.ClientSecret == "" {
		return nil, errors.New("openverse: a registered client ID and secret are needed")
	}
	return &Client{options: options, api: webapi.New(webapi.Options{
		Service: "Openverse", UserAgent: options.UserAgent, Timeout: 30 * time.Second, Interval: options.Interval, Detail: detail,
	})}, nil
}

// pageSize is the most results a search returns.
const pageSize = 20

// Search returns the best matches for text among the pictures with one of
// the licences.
func (c *Client) Search(ctx context.Context, text string, licences []string) ([]Picture, error) {
	pictures, err := c.search(ctx, text, licences)
	var status *webapi.StatusError
	if errors.As(err, &status) && status.Code == http.StatusUnauthorized {
		// The token was withdrawn before its time: ask for another, once.
		c.token = ""
		return c.search(ctx, text, licences)
	}
	return pictures, err
}

func (c *Client) search(ctx context.Context, text string, licences []string) ([]Picture, error) {
	if c.token == "" || !time.Now().Before(c.expires) {
		if err := c.authenticate(ctx); err != nil {
			return nil, err
		}
	}
	query := url.Values{
		"q":         {text},
		"license":   {strings.Join(licences, ",")},
		"page_size": {strconv.Itoa(pageSize)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.options.Endpoint+"/images/?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	var answer struct {
		Results []struct {
			Title          string `json:"title"`
			Creator        string `json:"creator"`
			Source         string `json:"source"`
			License        string `json:"license"`
			LicenseVersion string `json:"license_version"`
			LicenseURL     string `json:"license_url"`
			Page           string `json:"foreign_landing_url"`
			File           string `json:"url"`
			Width          int    `json:"width"`
			Height         int    `json:"height"`
			Tags           []struct {
				Name string `json:"name"`
			} `json:"tags"`
		} `json:"results"`
	}
	if err := c.do(req, &answer); err != nil {
		return nil, err
	}
	pictures := make([]Picture, len(answer.Results))
	for i, r := range answer.Results {
		pictures[i] = Picture{
			Title: r.Title, Creator: r.Creator, Source: r.Source, Licence: r.License, LicenceVersion: r.LicenseVersion,
			LicenceURL: r.LicenseURL, Page: r.Page, File: r.File, Width: r.Width, Height: r.Height,
		}
		for _, tag := range r.Tags {
			pictures[i].Tags = append(pictures[i].Tags, tag.Name)
		}
	}
	return pictures, nil
}

// authenticate asks for an access token, which Openverse gives for some
// hours.
func (c *Client) authenticate(ctx context.Context) error {
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.options.ClientID},
		"client_secret": {c.options.ClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.options.Endpoint+"/auth_tokens/token/",
		strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := c.do(req, &answer); err != nil {
		return fmt.Errorf("signing in: %w", err)
	}
	if answer.AccessToken == "" {
		return errors.New("signing in: Openverse gave no access token")
	}
	c.token = answer.AccessToken
	// A minute early, so that no token expires on its way.
	c.expires = time.Now().Add(time.Duration(answer.ExpiresIn)*time.Second - time.Minute)
	return nil
}

// do sends a request and reads the JSON answer.
func (c *Client) do(req *http.Request, answer any) error {
	req.Header.Set("Accept", "application/json")
	body, err := c.api.Do(req, 4<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, answer); err != nil {
		return fmt.Errorf("reading Openverse's answer: %w", err)
	}
	return nil
}

// detail is what Openverse says went wrong.
func detail(body []byte) string {
	var problem struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &problem)
	return problem.Detail
}

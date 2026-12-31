// Package classes reads the USC Schedule of Classes (classes.usc.edu).
// Public requests need no sign-in; Open signs in through USC SSO to include
// building and room locations.
package classes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/nsigel/usc-cli/auth"
	http "github.com/saucesteals/fhttp"
)

const apiURL = "https://classes.usc.edu/api/"

// ErrNotFound means the Schedule of Classes has nothing for the request, such
// as a course code that is not offered in the term.
var ErrNotFound = errors.New("not found in the Schedule of Classes")

// Doer performs HTTP requests for a Schedule of Classes client.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Client reads the Schedule of Classes API. It is safe for concurrent use.
type Client struct {
	http  Doer
	close func()
}

var sharedTransport = newSharedTransport()

func newSharedTransport() http.RoundTripper {
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport := base.Clone()
		transport.MaxIdleConns = 64
		transport.MaxIdleConnsPerHost = 16
		transport.IdleConnTimeout = 90 * time.Second
		return transport
	}
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}
}

// New returns an anonymous Schedule of Classes client.
func New() *Client {
	return &Client{http: &http.Client{
		Transport: sharedTransport,
		Timeout:   30 * time.Second,
	}}
}

// NewWithClient returns a Schedule of Classes client backed by httpClient, such
// as an authenticated *auth.Session.
func NewWithClient(httpClient Doer) *Client {
	return &Client{http: httpClient}
}

// Open signs in to classes.usc.edu through USC SSO and returns an authenticated
// client whose meeting responses include building and room locations.
func Open(ctx context.Context, options auth.Options) (*Client, error) {
	session, err := auth.Open(ctx, auth.SiteClasses, options)
	if err != nil {
		return nil, err
	}
	return &Client{
		http:  session,
		close: session.Close,
	}, nil
}

// Close releases any session owned by Open.
func (c *Client) Close() {
	if c != nil && c.close != nil {
		c.close()
	}
}

func (c *Client) get(ctx context.Context, path string, query url.Values, result any) error {
	if c == nil || c.http == nil {
		return errors.New("classes client is not initialized")
	}
	target := apiURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-CSRF", "1")
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		_ = response.Body.Close()
	}()

	if response.StatusCode == http.StatusNoContent {
		return fmt.Errorf("classes %s: %w", path, ErrNotFound)
	}
	if response.StatusCode != http.StatusOK {
		excerpt, _ := io.ReadAll(io.LimitReader(response.Body, 200))
		return fmt.Errorf("classes %s: HTTP %d: %s", path, response.StatusCode, strings.TrimSpace(string(excerpt)))
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("classes %s: decode response: %w", path, err)
	}
	return nil
}

func validateTermCode(termCode string) error {
	if len(termCode) != 5 || strings.Trim(termCode, "0123456789") != "" {
		return fmt.Errorf("term code must be five digits such as 20271, got %q", termCode)
	}
	return nil
}

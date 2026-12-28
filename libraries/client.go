package libraries

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nsigel/usc-cli/auth"
	http "github.com/saucesteals/fhttp"
)

const (
	primoBaseURL      = "https://uosc.primo.exlibrisgroup.com"
	primoVID          = "01USC_INST:01USC"
	almaOpenURLBase   = "https://na03.alma.exlibrisgroup.com/view/uresolver/01USC_INST/openurl"
	ezproxyLoginBase  = "https://libproxy.usc.edu/login"
	illiadTargetURL   = "https://usc.illiad.oclc.org/illiad/illiad.dll"
	illiadOpenURLBase = "https://usc.illiad.oclc.org/illiad/illiad.dll/OpenURL"
	userAgent         = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.7922.76 Safari/537.36"
)

type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

type Error struct {
	Code    string
	Message string
	URL     string
	Cause   error
}

func (e *Error) Error() string {
	if e.Cause != nil && e.Message == "" {
		return e.Cause.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error     { return e.Cause }
func (e *Error) ErrorCode() string { return e.Code }

type Client struct {
	publicHTTP Doer
	session    *auth.Session
	illiadBase string
}

func NewPublic() *Client {
	return &Client{
		publicHTTP: &http.Client{Timeout: 30 * time.Second},
	}
}

func Open(options auth.Options) (*Client, error) {
	session, err := auth.OpenSession(options, auth.CookiePolicy{})
	if err != nil {
		return nil, fmt.Errorf("open USC session: %w", err)
	}
	return &Client{
		publicHTTP: &http.Client{Timeout: 30 * time.Second},
		session:    session,
	}, nil
}

func (c *Client) Close() {
	if c != nil && c.session != nil {
		c.session.Close()
	}
}

func (c *Client) getPublic(ctx context.Context, target, accept, label string) ([]byte, error) {
	if c == nil || c.publicHTTP == nil {
		return nil, errors.New("libraries client has no HTTP transport")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.publicHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s: HTTP %d: %s", label, resp.StatusCode, strings.TrimSpace(string(body[:min(len(body), 200)])))
	}
	return body, nil
}

func (c *Client) requireSession() (*auth.Session, error) {
	if c == nil || c.session == nil {
		return nil, &auth.SiteError{Site: auth.SiteLibraries, Err: auth.ErrCredentialsRequired}
	}
	return c.session, nil
}

func (c *Client) authenticate(ctx context.Context, target, referer string) (*http.Response, error) {
	session, err := c.requireSession()
	if err != nil {
		return nil, err
	}
	resp, err := session.Authenticate(ctx, target, referer)
	if err != nil {
		return resp, auth.ForSite(auth.SiteLibraries, err)
	}
	return resp, nil
}

func proxyLoginURL(target string) string {
	return ezproxyLoginBase + "?url=" + target
}

func isEZproxyHost(host string) bool {
	host = strings.ToLower(host)
	return host == "libproxy.usc.edu" ||
		host == "libproxy1.usc.edu" || strings.HasSuffix(host, ".libproxy1.usc.edu") ||
		host == "libproxy2.usc.edu" || strings.HasSuffix(host, ".libproxy2.usc.edu")
}

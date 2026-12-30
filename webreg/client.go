// Package webreg is a client for USC Web Registration (webreg.usc.edu).
//
// WebReg is a server-rendered application: catalog, course bin, and checkout
// data are parsed from its pages, while course-bin changes use its small
// section API. The server keeps an active term per session, so every
// term-scoped method selects its term before reading or changing state.
package webreg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"

	"github.com/nsigel/usc-cli/auth"
	"github.com/nsigel/usc-cli/internal/dom"
	http "github.com/saucesteals/fhttp"
	"golang.org/x/net/html"
)

const (
	baseURL = "https://webreg.usc.edu"
	host    = "webreg.usc.edu"

	documentAccept      = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	maxRedirects        = 5
	maxTermPageAttempts = 5
	maxBody             = 16 << 20

	warmTermRequests    = 12
	warmTermConcurrency = 6
	loadBalancerCookie  = "DFKJOFDHFUEIR"
)

var errSessionInvalid = &auth.SiteError{Site: auth.SiteWebReg, Err: auth.ErrSessionInvalid}

// Doer is the HTTP surface the client needs. auth.Session satisfies it.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Client reads and changes WebReg state with an authenticated session. Page
// reads share per-node active-term state, while section API mutations
// (Add, Schedule, Unschedule, Remove) address their term in the URL path and
// may be called concurrently.
type Client struct {
	http    Doer
	session *auth.Session

	mu         sync.RWMutex
	tokenMu    sync.Mutex
	activeTerm string
	// ASP.NET Core accepts any of a session's tokens.
	requestVerificationToken string
}

// New creates a WebReg client from an authenticated HTTP client.
func New(httpClient Doer) *Client {
	session, _ := httpClient.(*auth.Session)
	return &Client{http: httpClient, session: session}
}

// Open signs in through USC SSO and returns an authenticated client. See
// auth.Options for supplying credentials and keeping the session between
// runs. It never prompts; authentication failures are *auth.SiteError values.
func Open(ctx context.Context, options auth.Options) (*Client, error) {
	session, err := auth.OpenSession(options, auth.CookiePolicy{})
	if err != nil {
		return nil, err
	}
	response, err := session.Authenticate(ctx, baseURL+"/Terms", "")
	if err != nil {
		if response != nil {
			response.Body.Close()
		}
		session.Close()
		return nil, auth.ForSite(auth.SiteWebReg, err)
	}
	client := New(session)
	if response != nil {
		defer response.Body.Close()
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			if data, readErr := io.ReadAll(io.LimitReader(response.Body, maxBody)); readErr == nil {
				client.seedFromTermsPage(dom.Parse(data))
			}
		}
	}
	return client, nil
}

// Close closes idle HTTP connections held by the underlying session.
func (c *Client) Close() {
	if c == nil || c.session == nil {
		return
	}
	c.session.Close()
}

func (c *Client) activeTermCode() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.activeTerm
}

func (c *Client) setActiveTerm(term string) {
	c.mu.Lock()
	c.activeTerm = term
	c.mu.Unlock()
}

func (c *Client) cachedRequestToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.requestVerificationToken
}

func (c *Client) setRequestToken(token string) {
	c.mu.Lock()
	c.requestVerificationToken = token
	c.mu.Unlock()
}

func (c *Client) seedFromTermsPage(document *html.Node) {
	c.rememberRequestToken(document)
	for _, term := range parseTerms(document) {
		if term.Active {
			c.setActiveTerm(term.Code)
			break
		}
	}
}

// Error describes a WebReg request the server rejected. Message is a short
// server explanation when one was safe to include. RedirectPath is the
// WebReg page a rejected request was sent to, such as /Acknowledgement, without
// its query string, which can carry tokens.
type Error struct {
	Operation    string
	Status       int
	Message      string
	RedirectPath string
}

func (e *Error) Error() string {
	description := fmt.Sprintf("WebReg %s: HTTP %d", e.Operation, e.Status)
	if e.RedirectPath != "" {
		description += " to " + e.RedirectPath
	}
	if e.Message != "" {
		description += ": " + e.Message
	}
	return description
}

// WarmTerm selects term across WebReg's backend nodes using short-lived
// connections so subsequent requests do not bounce to /Terms when Cloudflare
// rotates origin connections, then selects term on this client's main
// connection.
func (c *Client) WarmTerm(ctx context.Context, term string) error {
	if err := validTerm(term); err != nil {
		return err
	}
	if c.session != nil {
		freshClient, err := c.session.NewFreshClient(loadBalancerCookie)
		if err == nil {
			defer freshClient.CloseIdleConnections()
			path := "/Terms?term=" + url.QueryEscape(term) + "&handler=TermSelect"
			semaphore := make(chan struct{}, warmTermConcurrency)
			var waitGroup sync.WaitGroup
			var sessionInvalidErr error
			var errMu sync.Mutex

			for range warmTermRequests {
				waitGroup.Add(1)
				go func() {
					defer waitGroup.Done()
					select {
					case semaphore <- struct{}{}:
						defer func() { <-semaphore }()
					case <-ctx.Done():
						return
					}
					request, reqErr := c.newRequest(ctx, http.MethodGet, baseURL+path, nil, "/Terms")
					if reqErr != nil {
						return
					}
					request.Header.Set("Accept", documentAccept)
					response, doErr := freshClient.Do(request)
					if doErr != nil {
						return
					}
					_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
					_ = response.Body.Close()
					if response.StatusCode == http.StatusUnauthorized || landedOnSignIn(response) {
						errMu.Lock()
						sessionInvalidErr = errSessionInvalid
						errMu.Unlock()
						return
					}
					if response.StatusCode >= 300 && response.StatusCode < 400 {
						if location := response.Header.Get("Location"); location != "" {
							if next, parseErr := request.URL.Parse(location); parseErr == nil && signInURL(next) {
								errMu.Lock()
								sessionInvalidErr = errSessionInvalid
								errMu.Unlock()
							}
						}
					}
				}()
			}
			waitGroup.Wait()
			if sessionInvalidErr != nil {
				return sessionInvalidErr
			}
		}
	}
	return c.SelectTerm(ctx, term)
}

// SelectTerm makes term WebReg's active term for this session.
func (c *Client) SelectTerm(ctx context.Context, term string) error {
	if err := validTerm(term); err != nil {
		return err
	}
	c.setActiveTerm("")
	path := "/Terms?term=" + url.QueryEscape(term) + "&handler=TermSelect"
	request, err := c.newRequest(ctx, http.MethodGet, baseURL+path, nil, "/Terms")
	if err != nil {
		return err
	}
	request.Header.Set("Accept", documentAccept)
	response, data, err := c.do(request)
	if err != nil {
		return err
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		location := response.Header.Get("Location")
		next, err := response.Request.URL.Parse(location)
		if err != nil || location == "" {
			return &Error{Operation: "GET " + path, Status: response.StatusCode, Message: "redirect without a location"}
		}
		if signInURL(next) {
			return errSessionInvalid
		}
		targetPath := strings.TrimRight(next.Path, "/")
		if strings.EqualFold(next.Host, "webreg.usc.edu") &&
			(strings.EqualFold(targetPath, "/Departments") ||
				strings.EqualFold(targetPath, "/Acknowledgement") ||
				strings.EqualFold(targetPath, "/Restrictions")) {
			c.setActiveTerm(term)
			return nil
		}
		return &Error{Operation: "GET " + path, Status: response.StatusCode, Message: safeServerMessage(data), RedirectPath: next.Path}
	}
	if response.StatusCode == http.StatusUnauthorized {
		return errSessionInvalid
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &Error{Operation: "GET " + path, Status: response.StatusCode, Message: safeServerMessage(data)}
	}
	if strings.EqualFold(strings.TrimRight(response.Request.URL.Path, "/"), "/Departments") {
		c.setActiveTerm(term)
		return nil
	}
	for _, listed := range parseTerms(dom.Parse(data)) {
		if listed.Code == term && listed.Active {
			c.setActiveTerm(term)
			return nil
		}
	}
	return &Error{Operation: "GET " + path, Status: response.StatusCode, Message: "WebReg did not select term " + term}
}

func (c *Client) useTerm(ctx context.Context, term string) error {
	if err := validTerm(term); err != nil {
		return err
	}
	if c.activeTermCode() == term {
		return nil
	}
	return c.SelectTerm(ctx, term)
}

func validTerm(term string) error {
	_, err := termName(term)
	return err
}

func termName(term string) (string, error) {
	if len(term) != 5 || strings.Trim(term[:4], "0123456789") != "" {
		return "", fmt.Errorf("term must be a five-digit WebReg term code such as 20271, got %q", term)
	}
	switch term[4] {
	case '1':
		return "Spring " + term[:4], nil
	case '2':
		return "Summer " + term[:4], nil
	case '3':
		return "Fall " + term[:4], nil
	default:
		return "", fmt.Errorf("term must end in 1 (Spring), 2 (Summer), or 3 (Fall), got %q", term)
	}
}

func normalizedPath(raw string) string {
	pathOnly, _, _ := strings.Cut(raw, "?")
	trimmed := strings.TrimRight(pathOnly, "/")
	if trimmed == "" {
		return "/"
	}
	return trimmed
}

func activeTermName(document *html.Node) string {
	return strings.TrimSuffix(text(dom.FindFirst(document, dom.ID("activeTermTab"))), " Classes")
}

// termPage loads a term-scoped WebReg page and verifies both the final URL
// path and #activeTermTab. WebReg backend nodes keep activeTerm in per-node
// memory, so requests can hit a node that redirects to /Terms or renders
// another term; termPage clears activeTerm and retries via useTerm instead of
// returning wrong-page data.
func (c *Client) termPage(ctx context.Context, term, path, referer string) ([]byte, *html.Node, error) {
	expectedName, err := termName(term)
	if err != nil {
		return nil, nil, err
	}
	expectedPath := normalizedPath(path)
	var lastErr error
	for range maxTermPageAttempts {
		if err := c.useTerm(ctx, term); err != nil {
			return nil, nil, err
		}
		data, err := c.page(ctx, path, referer)
		if err != nil {
			var webRegErr *Error
			if errors.As(err, &webRegErr) && strings.EqualFold(webRegErr.RedirectPath, "/Terms") {
				c.setActiveTerm("")
				lastErr = err
				continue
			}
			return nil, nil, err
		}
		document := dom.Parse(data)
		active := activeTermName(document)
		if strings.EqualFold(active, expectedName) {
			c.rememberRequestToken(document)
			return data, document, nil
		}
		c.setActiveTerm("")
		message := "page did not identify an active term"
		if active != "" {
			message = fmt.Sprintf("showed %s instead of term %s", active, term)
		}
		lastErr = &Error{Operation: "GET " + expectedPath, Status: http.StatusOK, Message: message}
	}
	return nil, nil, lastErr
}

func (c *Client) page(ctx context.Context, path, referer string) ([]byte, error) {
	expectedPath := normalizedPath(path)
	target := baseURL + path
	for range maxRedirects + 1 {
		request, err := c.newRequest(ctx, http.MethodGet, target, nil, referer)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Accept", documentAccept)
		response, data, err := c.do(request)
		if err != nil {
			return nil, err
		}
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			next, err := response.Request.URL.Parse(response.Header.Get("Location"))
			if err != nil || response.Header.Get("Location") == "" {
				return nil, &Error{Operation: "GET " + expectedPath, Status: response.StatusCode, Message: "redirect without a location"}
			}
			if signInURL(next) {
				return nil, errSessionInvalid
			}
			nextPath := normalizedPath(next.Path)
			if !strings.EqualFold(nextPath, expectedPath) {
				return nil, &Error{Operation: "GET " + expectedPath, Status: response.StatusCode, Message: safeServerMessage(data), RedirectPath: nextPath}
			}
			referer, target = response.Request.URL.Path, next.String()
			continue
		}
		if finalPath := normalizedPath(response.Request.URL.Path); !strings.EqualFold(finalPath, expectedPath) {
			status := response.StatusCode
			if prior := response.Request.Response; prior != nil {
				status = prior.StatusCode
			} else if status >= 200 && status < 300 {
				status = http.StatusFound
			}
			return nil, &Error{Operation: "GET " + expectedPath, Status: status, Message: safeServerMessage(data), RedirectPath: finalPath}
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, &Error{Operation: "GET " + expectedPath, Status: response.StatusCode, Message: safeServerMessage(data)}
		}
		return data, nil
	}
	return nil, fmt.Errorf("WebReg GET %s: too many redirects", expectedPath)
}

// postForm submits a page's form the way a browser navigation does.
func (c *Client) postForm(ctx context.Context, path string, form url.Values, referer string) ([]byte, error) {
	return c.post(ctx, path, form, referer, map[string]string{
		"Accept":       documentAccept,
		"Content-Type": "application/x-www-form-urlencoded",
	})
}

// postAJAX calls WebReg's section API the way its page scripts do.
func (c *Client) postAJAX(ctx context.Context, path string, form url.Values, referer string) ([]byte, error) {
	return c.post(ctx, path, form, referer, map[string]string{
		"Accept":           "*/*",
		"Content-Type":     "application/x-www-form-urlencoded; charset=UTF-8",
		"X-Requested-With": "XMLHttpRequest",
		"X-Csrf":           "1",
	})
}

func (c *Client) post(ctx context.Context, path string, form url.Values, referer string, headers map[string]string) ([]byte, error) {
	request, err := c.newRequest(ctx, http.MethodPost, baseURL+path, strings.NewReader(form.Encode()), referer)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Origin", baseURL)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, data, err := c.do(request)
	if err != nil {
		return nil, err
	}
	redirectPath := ""
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		if location := response.Header.Get("Location"); location != "" {
			next, err := response.Request.URL.Parse(location)
			if err == nil && signInURL(next) {
				return nil, errSessionInvalid
			}
			if err == nil {
				redirectPath = next.Path
				if strings.EqualFold(normalizedPath(redirectPath), "/Terms") {
					c.setActiveTerm("")
				}
			}
		}
	}
	if response.StatusCode == http.StatusUnauthorized {
		return nil, errSessionInvalid
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &Error{Operation: "POST " + path, Status: response.StatusCode, Message: safeServerMessage(data), RedirectPath: redirectPath}
	}
	return data, nil
}

func (c *Client) newRequest(ctx context.Context, method, target string, body io.Reader, referer string) (*http.Request, error) {
	if c == nil || c.http == nil {
		return nil, errors.New("WebReg client has no HTTP transport")
	}
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if referer != "" {
		request.Header.Set("Referer", baseURL+referer)
	}
	return request, nil
}

func (c *Client) do(request *http.Request) (*http.Response, []byte, error) {
	response, err := c.http.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody))
	if err != nil {
		return nil, nil, err
	}
	if response.Request == nil {
		response.Request = request
	}
	if landedOnSignIn(response) {
		return nil, nil, errSessionInvalid
	}
	return response, data, nil
}

// landedOnSignIn catches a transport that followed redirects by itself: the
// sign-in page then arrives as a 200, and only its URL gives it away.
func landedOnSignIn(response *http.Response) bool {
	return signInURL(response.Request.URL)
}

func signInURL(location *url.URL) bool {
	if location == nil {
		return false
	}
	if location.Host != "" && location.Host != host {
		return true
	}
	path := strings.ToLower(location.Path)
	return strings.HasPrefix(path, "/auth/login") || path == "/signin-oidc"
}

// safeServerMessage returns a short server explanation, or nothing when the
// body is a full page or may echo session state.
func safeServerMessage(data []byte) string {
	message := text(dom.Parse(data))
	if len(data) > 2048 || len(message) > 300 {
		return ""
	}
	lower := strings.ToLower(message)
	if strings.Contains(lower, "token") || strings.Contains(lower, "cookie") {
		return ""
	}
	return message
}

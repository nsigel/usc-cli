package auth

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"slices"

	http "github.com/saucesteals/fhttp"
)

type Session struct {
	authenticator *authenticator
	options       Options
	credentials   Credentials
	policy        CookiePolicy
}

type CookiePolicy struct {
	ResetDomains    []string
	PreserveCookies []string
}

func OpenSession(options Options, policy CookiePolicy) (*Session, error) {
	if options.SessionStore != nil && options.SessionFile != "" {
		return nil, errors.New("set either SessionStore or SessionFile, not both")
	}
	if options.SessionFile != "" {
		options.SessionStore = FileSessionStore{Path: options.SessionFile}
	}
	credentials, err := options.ResolveCredentials()
	if err != nil {
		return nil, err
	}
	authenticator, err := newAuthenticator()
	if err != nil {
		return nil, err
	}
	authenticator.requestDuoPasscode = options.RequestDuoPasscode
	authenticator.duoPasscode = options.DuoPasscode
	authenticator.duoPushDevice = options.DuoPushDevice
	authenticator.duoSMSDevice = options.DuoSMSDevice
	authenticator.duoPushStarted = options.DuoPushStarted
	if options.SessionStore != nil {
		if err := loadStoredSession(options.SessionStore, authenticator.jar, policy.ResetDomains); err != nil {
			return nil, err
		}
	}
	return &Session{authenticator: authenticator, options: options, credentials: credentials, policy: policy}, nil
}

// Close closes idle HTTP connections held by the session.
func (s *Session) Close() {
	if s == nil || s.authenticator == nil || s.authenticator.client == nil {
		return
	}
	s.authenticator.client.CloseIdleConnections()
}

func (s *Session) Do(request *http.Request) (*http.Response, error) {
	if _, hasDeadline := request.Context().Deadline(); !hasDeadline {
		ctx, cancel := context.WithTimeout(request.Context(), defaultRequestTimeout)
		defer cancel()
		request = request.WithContext(ctx)
	}
	return s.authenticator.client.Do(request)
}

// NewFreshClient returns a short-lived client that sends this session's current
// cookies (except any excluded by name) over fresh non-keep-alive connections
// without modifying the session's cookie jar. Call CloseIdleConnections when done.
func (s *Session) NewFreshClient(excludeCookies ...string) (*http.Client, error) {
	if s == nil || s.authenticator == nil || s.authenticator.jar == nil {
		return nil, errors.New("session is not initialized")
	}
	transport, err := newChromeTransport(true)
	if err != nil {
		return nil, err
	}
	return &http.Client{
		Transport:     unquoteCookieTransport{base: transport},
		Jar:           readOnlySessionJar{source: s.authenticator.jar, exclude: excludeCookies},
		Timeout:       pageTimeout,
		CheckRedirect: neverFollowRedirects,
	}, nil
}

type readOnlySessionJar struct {
	source  *sessionJar
	exclude []string
}

func (jar readOnlySessionJar) SetCookies(*url.URL, []*http.Cookie) {}

func (jar readOnlySessionJar) Cookies(target *url.URL) []*http.Cookie {
	cookies := jar.source.Cookies(target)
	if len(jar.exclude) == 0 {
		return cookies
	}
	filtered := make([]*http.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if slices.Contains(jar.exclude, cookie.Name) {
			continue
		}
		filtered = append(filtered, cookie)
	}
	return filtered
}

func (s *Session) Authenticate(ctx context.Context, target, referer string) (*http.Response, error) {
	var refererURL *url.URL
	if referer != "" {
		parsed, err := url.ParseRequestURI(referer)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return nil, errors.New("referer must be an absolute HTTPS URL")
		}
		refererURL = parsed
	}
	page, err := s.authenticator.open(ctx, target, s.credentials, refererURL)
	if err != nil {
		forgetRejected(s.options.CredentialsFile, err, s.credentials)
		return nil, err
	}
	response := &http.Response{
		StatusCode: page.Status,
		Header:     page.Header,
		Body:       io.NopCloser(bytes.NewReader(page.Body)),
		Request:    &http.Request{URL: page.URL},
	}
	return response, s.save()
}

func (s *Session) save() error {
	store := s.options.SessionStore
	if store == nil {
		return nil
	}
	cookies := s.authenticator.jar.snapshot()
	if len(s.policy.ResetDomains) > 0 && len(s.policy.PreserveCookies) > 0 {
		previous, err := store.Load()
		if err != nil && !errors.Is(err, ErrSessionNotFound) {
			return err
		}
		preserved := func(entry StoredCookie) bool {
			return cookieMatchesDomains(entry, s.policy.ResetDomains) && slices.Contains(s.policy.PreserveCookies, entry.Cookie.Name)
		}
		cookies = slices.DeleteFunc(cookies, preserved)
		for _, entry := range previous {
			if preserved(entry) && !expired(entry.Cookie) {
				source, err := url.ParseRequestURI(entry.SetBy)
				if err != nil || source.Scheme != "https" || source.Host == "" {
					return errors.New("invalid cookie source in session")
				}
				cookies = append(cookies, entry)
			}
		}
		sortStoredCookies(cookies)
	}
	return store.Save(cookies)
}

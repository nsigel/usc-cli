package libraries

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"path"
	"strings"

	"github.com/nsigel/usc-cli/internal/dom"
	http "github.com/saucesteals/fhttp"
	"golang.org/x/net/html"
)

type DownloadOptions struct {
	Proxy bool
	Raw   bool
}

type DownloadMeta struct {
	Target      string `json:"target"`
	FinalURL    string `json:"final_url"`
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	Proxied     bool   `json:"proxied,omitempty"`
}

const maxDownloadRedirects = 15

func (c *Client) Download(ctx context.Context, target string, opts DownloadOptions) (*DownloadMeta, io.ReadCloser, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, nil, errors.New("download target (URL, DOI, or record ID) is required")
	}

	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return c.downloadURL(ctx, target, target, "", opts)
	}

	// Otherwise resolve DOI or Primo record ID into candidate URLs.
	var resolved ResolveResult
	var err error
	if looksLikeDOI(target) {
		resolved, err = c.Resolve(ctx, ResolveOptions{DOI: target})
	} else {
		resolved, err = c.Resolve(ctx, ResolveOptions{RecordID: target})
	}
	if err != nil {
		return nil, nil, err
	}

	var candidates []string
	seen := map[string]bool{}
	addCandidate := func(u string) {
		u = strings.TrimSpace(u)
		if u != "" && !seen[u] {
			seen[u] = true
			candidates = append(candidates, u)
		}
	}
	for _, link := range resolved.Links {
		if link.Kind == "unpaywall" || link.Kind == "fulltext" {
			addCandidate(link.URL)
		}
	}
	for _, svc := range resolved.OnlineServices {
		addCandidate(svc.ResolutionURL)
	}
	if len(candidates) == 0 {
		return nil, nil, &Error{
			Code:    "libraries_no_online_access",
			Message: "no online full-text links found for this item; request a scan via ILLiad",
			URL:     resolved.ILLiadURL,
		}
	}

	var lastErr error
	for _, candidate := range candidates {
		meta, body, err := c.downloadURL(ctx, target, candidate, resolved.Title, opts)
		if err == nil {
			return meta, body, nil
		}
		lastErr = err
	}
	return nil, nil, lastErr
}

func (c *Client) downloadURL(ctx context.Context, originalTarget, rawURL, suggestedTitle string, opts DownloadOptions) (*DownloadMeta, io.ReadCloser, error) {
	startURL := rawURL
	proxied := false
	if opts.Proxy {
		parsed, err := url.Parse(rawURL)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid URL %q: %w", rawURL, err)
		}
		if !isEZproxyHost(parsed.Hostname()) {
			startURL = proxyLoginURL(rawURL)
			proxied = true
		}
	}

	resp, finalURL, usedProxy, err := c.followForDownload(ctx, startURL, "")
	if err != nil {
		return nil, nil, err
	}
	proxied = proxied || usedProxy

	// Read a small prefix to detect PDF magic bytes or inspect HTML.
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if opts.Raw || isDownloadableContentType(ct) {
		return c.wrapStream(originalTarget, finalURL, suggestedTitle, proxied, resp, nil)
	}

	head := make([]byte, 512)
	n, readErr := io.ReadFull(resp.Body, head)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		resp.Body.Close()
		return nil, nil, readErr
	}
	head = head[:n]
	if bytes.HasPrefix(head, []byte("%PDF-")) {
		return c.wrapStream(originalTarget, finalURL, suggestedTitle, proxied, resp, head)
	}

	// If HTML, attempt to discover a direct PDF link on the publisher landing page.
	if strings.Contains(ct, "text/html") || bytes.Contains(bytes.ToLower(head), []byte("<html")) || bytes.Contains(bytes.ToLower(head), []byte("<!doctype")) {
		rest, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		htmlBytes := append(head, rest...)
		pdfURL := extractPDFLink(finalURL, htmlBytes)
		if pdfURL == "" {
			return nil, nil, &Error{
				Code:    "libraries_pdf_not_found",
				Message: fmt.Sprintf("landing page at %s did not expose a direct PDF link; pass --raw to save the page or request via ILLiad", finalURL),
				URL:     finalURL,
			}
		}

		pdfResp, pdfFinalURL, pdfProxied, err := c.followForDownload(ctx, pdfURL, finalURL)
		if err != nil {
			return nil, nil, err
		}
		pdfCT := strings.ToLower(pdfResp.Header.Get("Content-Type"))
		if isDownloadableContentType(pdfCT) {
			return c.wrapStream(originalTarget, pdfFinalURL, suggestedTitle, proxied || pdfProxied, pdfResp, nil)
		}
		pdfHead := make([]byte, 512)
		pn, pErr := io.ReadFull(pdfResp.Body, pdfHead)
		if pErr != nil && !errors.Is(pErr, io.EOF) && !errors.Is(pErr, io.ErrUnexpectedEOF) {
			pdfResp.Body.Close()
			return nil, nil, pErr
		}
		pdfHead = pdfHead[:pn]
		if bytes.HasPrefix(pdfHead, []byte("%PDF-")) {
			return c.wrapStream(originalTarget, pdfFinalURL, suggestedTitle, proxied || pdfProxied, pdfResp, pdfHead)
		}
		pdfResp.Body.Close()
		return nil, nil, &Error{
			Code:    "libraries_not_pdf",
			Message: fmt.Sprintf("resolved link %s returned %s instead of a PDF", pdfFinalURL, pdfResp.Header.Get("Content-Type")),
			URL:     pdfFinalURL,
		}
	}

	return c.wrapStream(originalTarget, finalURL, suggestedTitle, proxied, resp, head)
}

func (c *Client) wrapStream(target, finalURL, suggestedTitle string, proxied bool, resp *http.Response, prefix []byte) (*DownloadMeta, io.ReadCloser, error) {
	ct := resp.Header.Get("Content-Type")
	if ct == "" && bytes.HasPrefix(prefix, []byte("%PDF-")) {
		ct = "application/pdf"
	}
	name := inferDownloadFilename(resp.Header.Get("Content-Disposition"), finalURL, suggestedTitle, ct)
	var body io.ReadCloser = resp.Body
	if len(prefix) > 0 {
		body = struct {
			io.Reader
			io.Closer
		}{
			Reader: io.MultiReader(bytes.NewReader(prefix), resp.Body),
			Closer: resp.Body,
		}
	}
	return &DownloadMeta{
		Target:      target,
		FinalURL:    finalURL,
		ContentType: ct,
		Filename:    name,
		Proxied:     proxied,
	}, body, nil
}

func (c *Client) followForDownload(ctx context.Context, startURL, initialReferer string) (*http.Response, string, bool, error) {
	current := startURL
	referer := initialReferer
	proxied := false

	for step := 0; step < maxDownloadRedirects; step++ {
		parsed, err := url.Parse(current)
		if err != nil {
			return nil, "", proxied, fmt.Errorf("invalid URL %q: %w", current, err)
		}
		if isEZproxyHost(parsed.Hostname()) {
			proxied = true
			if parsed.Path == "/login" || parsed.Path == "/connect" {
				resp, err := c.authenticate(ctx, current, referer)
				if err != nil {
					return nil, "", proxied, err
				}
				finalURL := current
				if resp.Request != nil && resp.Request.URL != nil {
					finalURL = resp.Request.URL.String()
				}
				if resp.StatusCode >= 300 && resp.StatusCode < 400 {
					loc := resp.Header.Get("Location")
					resp.Body.Close()
					if loc == "" {
						return nil, "", proxied, fmt.Errorf("redirect from %s missing Location", finalURL)
					}
					nextBase, _ := url.Parse(finalURL)
					next, err := nextBase.Parse(loc)
					if err != nil {
						return nil, "", proxied, err
					}
					referer = finalURL
					current = next.String()
					continue
				}
				return resp, finalURL, proxied, nil
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current, nil)
		if err != nil {
			return nil, "", proxied, err
		}
		req.Header.Set("Accept", "application/pdf,application/octet-stream;q=0.9,text/html,application/xhtml+xml;q=0.8,*/*;q=0.1")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		if referer != "" {
			req.Header.Set("Referer", referer)
		}

		var resp *http.Response
		if c.session != nil {
			resp, err = c.session.Do(req)
		} else {
			req.Header.Set("User-Agent", userAgent)
			resp, err = c.publicHTTP.Do(req)
		}
		if err != nil {
			return nil, "", proxied, err
		}

		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if loc == "" {
				return nil, "", proxied, fmt.Errorf("redirect from %s missing Location", current)
			}
			next, err := parsed.Parse(loc)
			if err != nil {
				return nil, "", proxied, err
			}
			referer = current
			current = next.String()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
			resp.Body.Close()
			return nil, "", proxied, fmt.Errorf("download %s: HTTP %d: %s", current, resp.StatusCode, strings.TrimSpace(string(snippet)))
		}
		return resp, current, proxied, nil
	}
	return nil, "", proxied, fmt.Errorf("download exceeded %d redirects", maxDownloadRedirects)
}

func isDownloadableContentType(ct string) bool {
	ct = strings.ToLower(ct)
	return strings.HasPrefix(ct, "application/pdf") ||
		strings.HasPrefix(ct, "application/epub") ||
		strings.HasPrefix(ct, "application/zip") ||
		strings.HasPrefix(ct, "application/x-pdf")
}

func extractPDFLink(baseURL string, body []byte) string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	doc := dom.Parse(body)
	resolve := func(raw string) string {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return ""
		}
		u, err := base.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
		return u.String()
	}

	// 1. Standard academic metadata tags.
	for _, metaName := range []string{"citation_pdf_url", "eprints.document_url", "wkhealth_pdf_url"} {
		for _, meta := range dom.FindAll(doc, dom.Tag("meta")) {
			if strings.EqualFold(dom.Attr(meta, "name"), metaName) {
				if u := resolve(dom.Attr(meta, "content")); u != "" {
					return u
				}
			}
		}
	}

	// 2. <link rel="alternate" type="application/pdf" href="...">
	for _, link := range dom.FindAll(doc, dom.Tag("link")) {
		if strings.EqualFold(dom.Attr(link, "type"), "application/pdf") {
			if u := resolve(dom.Attr(link, "href")); u != "" {
				return u
			}
		}
	}

	// 3. Anchor links clearly pointing to a PDF.
	for _, a := range dom.FindAll(doc, dom.Tag("a")) {
		href := strings.TrimSpace(dom.Attr(a, "href"))
		if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(href), "javascript:") {
			continue
		}
		lower := strings.ToLower(href)
		if strings.HasSuffix(lower, ".pdf") || strings.Contains(lower, ".pdf?") ||
			strings.Contains(lower, "/article-pdf/") || strings.Contains(lower, "/pdf/") ||
			strings.Contains(lower, "download=pdf") || strings.Contains(lower, "/epdf/") {
			if u := resolve(href); u != "" {
				return u
			}
		}
	}

	// 4. Embedded iframe/object PDF.
	for _, node := range dom.FindAll(doc, func(n *html.Node) bool { return n.Data == "iframe" || n.Data == "embed" }) {
		src := strings.TrimSpace(dom.Attr(node, "src"))
		if strings.Contains(strings.ToLower(src), ".pdf") {
			if u := resolve(src); u != "" {
				return u
			}
		}
	}

	return ""
}

func inferDownloadFilename(disposition, finalURL, suggestedTitle, contentType string) string {
	if disposition != "" {
		if _, params, err := mime.ParseMediaType(disposition); err == nil {
			if fn := strings.TrimSpace(params["filename"]); fn != "" {
				return path.Base(fn)
			}
		}
	}
	ext := ".pdf"
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "pdf"):
		ext = ".pdf"
	case strings.Contains(ct, "epub"):
		ext = ".epub"
	case strings.Contains(ct, "html"):
		ext = ".html"
	case strings.Contains(ct, "zip"):
		ext = ".zip"
	}
	if suggestedTitle != "" {
		return suggestedTitle + ext
	}
	if u, err := url.Parse(finalURL); err == nil {
		base := path.Base(u.Path)
		if base != "" && base != "/" && base != "." {
			if path.Ext(base) == "" {
				return base + ext
			}
			return base
		}
	}
	return "document" + ext
}

func looksLikeDOI(value string) bool {
	v := strings.TrimSpace(value)
	return strings.HasPrefix(v, "10.") || strings.HasPrefix(strings.ToLower(v), "doi:")
}

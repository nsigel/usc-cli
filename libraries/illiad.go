package libraries

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/nsigel/usc-cli/auth"
	"github.com/nsigel/usc-cli/internal/dom"
	http "github.com/saucesteals/fhttp"
	"golang.org/x/net/html"
)

type ILLiadStatus struct {
	Registered      bool   `json:"registered"`
	Username        string `json:"username,omitempty"`
	BaseURL         string `json:"base_url,omitempty"`
	RegistrationURL string `json:"registration_url,omitempty"`
}

type ILLiadRequest struct {
	TransactionNumber int    `json:"transaction_number"`
	Type              string `json:"type,omitempty"`
	Title             string `json:"title,omitempty"`
	Author            string `json:"author,omitempty"`
	Status            string `json:"status,omitempty"`
	Date              string `json:"date,omitempty"`
	PDFURL            string `json:"pdf_url,omitempty"`
}

type ILLiadRequestDetail struct {
	TransactionNumber int               `json:"transaction_number"`
	Fields            map[string]string `json:"fields"`
	PDFURL            string            `json:"pdf_url,omitempty"`
}

type ILLiadSubmitOptions struct {
	Type           string // "article", "chapter", "book"
	Title          string // journal title (article) or book title (chapter/book)
	ArticleTitle   string // article title or chapter title
	Author         string
	Volume         string
	Issue          string
	Year           string
	Pages          string
	ISSN           string // ISSN or ISBN
	DOI            string
	CallNumber     string
	Publisher      string
	NotWantedAfter string
	Notes          string
}

type ILLiadSubmitResult struct {
	Submitted         bool   `json:"submitted"`
	TransactionNumber int    `json:"transaction_number,omitempty"`
	Type              string `json:"type"`
	Message           string `json:"message,omitempty"`
}

var tnPattern = regexp.MustCompile(`(?i)(?:transaction(?:\s+number)?|tn)[:#\s]+(\d{4,12})`)

func (c *Client) ILLiadStatus(ctx context.Context) (ILLiadStatus, error) {
	body, finalURL, registered, username, err := c.openILLiad(ctx)
	if err != nil {
		return ILLiadStatus{}, err
	}
	_ = body
	status := ILLiadStatus{
		Registered: registered,
		Username:   username,
		BaseURL:    finalURL,
	}
	if !registered {
		status.RegistrationURL = proxyLoginURL(illiadTargetURL)
	}
	return status, nil
}

func (c *Client) ILLiadRequests(ctx context.Context, view string) ([]ILLiadRequest, error) {
	if err := c.ensureILLiadRegistered(ctx); err != nil {
		return nil, err
	}
	formID, err := illiadViewForm(view)
	if err != nil {
		return nil, err
	}
	page, finalURL, err := c.illiadGET(ctx, fmt.Sprintf("%s?Action=10&Form=%s", c.illiadBase, formID))
	if err != nil {
		return nil, err
	}
	return parseILLiadRequestsTable(page, finalURL), nil
}

func (c *Client) ILLiadRequestDetail(ctx context.Context, transactionNumber int) (ILLiadRequestDetail, error) {
	if transactionNumber < 1 {
		return ILLiadRequestDetail{}, errors.New("transaction number must be positive")
	}
	if err := c.ensureILLiadRegistered(ctx); err != nil {
		return ILLiadRequestDetail{}, err
	}
	page, finalURL, err := c.illiadGET(ctx, fmt.Sprintf("%s?Action=10&Form=63&Value=%d", c.illiadBase, transactionNumber))
	if err != nil {
		return ILLiadRequestDetail{}, err
	}
	return parseILLiadDetail(page, finalURL, transactionNumber), nil
}

func (c *Client) ILLiadDownload(ctx context.Context, transactionNumber int) (*DownloadMeta, io.ReadCloser, error) {
	if transactionNumber < 1 {
		return nil, nil, errors.New("transaction number must be positive")
	}
	if err := c.ensureILLiadRegistered(ctx); err != nil {
		return nil, nil, err
	}
	downloadURL := fmt.Sprintf("%s?Action=10&Form=75&Value=%d", c.illiadBase, transactionNumber)
	return c.downloadURL(ctx, strconv.Itoa(transactionNumber), downloadURL, fmt.Sprintf("illiad-%d", transactionNumber), DownloadOptions{})
}

func (c *Client) ILLiadSubmit(ctx context.Context, opts ILLiadSubmitOptions) (ILLiadSubmitResult, error) {
	reqType := strings.ToLower(strings.TrimSpace(opts.Type))
	var formID string
	switch reqType {
	case "article":
		formID = "22"
		if strings.TrimSpace(opts.Title) == "" || strings.TrimSpace(opts.ArticleTitle) == "" {
			return ILLiadSubmitResult{}, errors.New("article requests require --title (journal title) and --article-title")
		}
	case "chapter":
		formID = "23"
		if strings.TrimSpace(opts.Title) == "" || strings.TrimSpace(opts.ArticleTitle) == "" {
			return ILLiadSubmitResult{}, errors.New("chapter requests require --title (book title) and --article-title (chapter title)")
		}
	case "book", "loan":
		reqType = "book"
		formID = "21"
		if strings.TrimSpace(opts.Title) == "" {
			return ILLiadSubmitResult{}, errors.New("book requests require --title")
		}
	default:
		return ILLiadSubmitResult{}, fmt.Errorf("unknown request type %q (expected article, chapter, or book)", opts.Type)
	}

	if err := c.ensureILLiadRegistered(ctx); err != nil {
		return ILLiadSubmitResult{}, err
	}

	formURL := fmt.Sprintf("%s?Action=10&Form=%s", c.illiadBase, formID)
	page, finalURL, err := c.illiadGET(ctx, formURL)
	if err != nil {
		return ILLiadSubmitResult{}, err
	}

	doc := dom.Parse(page)
	formNode := findILLiadForm(doc)
	if formNode == nil {
		return ILLiadSubmitResult{}, errors.New("ILLiad request form not found on page")
	}

	values := url.Values{}
	availableFields := map[string]bool{}
	for _, node := range dom.FindAll(formNode, func(n *html.Node) bool {
		return n.Data == "input" || n.Data == "select" || n.Data == "textarea"
	}) {
		name := dom.Attr(node, "name")
		if name == "" {
			continue
		}
		availableFields[name] = true
		if node.Data == "input" && strings.EqualFold(dom.Attr(node, "type"), "hidden") {
			values.Set(name, dom.Attr(node, "value"))
		}
	}

	setIfPresent := func(val string, candidates ...string) {
		val = strings.TrimSpace(val)
		if val == "" {
			return
		}
		for _, field := range candidates {
			if availableFields[field] {
				values.Set(field, val)
				return
			}
		}
		if len(candidates) > 0 {
			values.Set(candidates[0], val)
		}
	}

	switch reqType {
	case "article":
		setIfPresent(opts.Title, "PhotoJournalTitle")
		setIfPresent(opts.ArticleTitle, "PhotoArticleTitle")
		setIfPresent(opts.Author, "PhotoArticleAuthor")
		setIfPresent(opts.Volume, "PhotoJournalVolume")
		setIfPresent(opts.Issue, "PhotoJournalIssue")
		setIfPresent(opts.Year, "PhotoJournalYear")
		setIfPresent(opts.Pages, "PhotoJournalInclusivePages")
		setIfPresent(opts.ISSN, "ISSN")
		setIfPresent(opts.DOI, "DOI")
		setIfPresent(opts.CallNumber, "CallNumber")
	case "chapter":
		setIfPresent(opts.Title, "PhotoJournalTitle", "LoanTitle")
		setIfPresent(opts.ArticleTitle, "PhotoArticleTitle")
		setIfPresent(opts.Author, "PhotoItemAuthor", "PhotoArticleAuthor", "LoanAuthor")
		setIfPresent(opts.Volume, "PhotoJournalVolume")
		setIfPresent(opts.Year, "PhotoJournalYear", "LoanDate")
		setIfPresent(opts.Pages, "PhotoJournalInclusivePages")
		setIfPresent(opts.ISSN, "ISSN")
		setIfPresent(opts.Publisher, "PhotoItemPublisher", "LoanPublisher")
		setIfPresent(opts.CallNumber, "CallNumber")
	case "book":
		setIfPresent(opts.Title, "LoanTitle")
		setIfPresent(opts.Author, "LoanAuthor")
		setIfPresent(opts.Publisher, "LoanPublisher")
		setIfPresent(opts.Year, "LoanDate")
		setIfPresent(opts.ISSN, "ISSN")
		setIfPresent(opts.CallNumber, "CallNumber")
	}
	setIfPresent(opts.NotWantedAfter, "NotWantedAfter")
	setIfPresent(opts.Notes, "Notes")
	values.Set("SubmitButton", "Submit Request")

	action := dom.Attr(formNode, "action")
	if action == "" {
		action = c.illiadBase
	}
	base, _ := url.Parse(finalURL)
	postURL, err := base.Parse(action)
	if err != nil {
		return ILLiadSubmitResult{}, err
	}

	respPage, _, err := c.illiadPOST(ctx, postURL.String(), formURL, values)
	if err != nil {
		return ILLiadSubmitResult{}, err
	}

	statusMsg := extractILLiadStatusMessage(respPage)
	if isILLiadFormError(respPage, statusMsg) {
		msg := statusMsg
		if msg == "" {
			msg = "ILLiad rejected the request; verify all required fields"
		}
		return ILLiadSubmitResult{}, &Error{Code: "libraries_illiad_submit_failed", Message: msg}
	}

	tn := extractTransactionNumber(respPage)
	return ILLiadSubmitResult{
		Submitted:         true,
		TransactionNumber: tn,
		Type:              reqType,
		Message:           statusMsg,
	}, nil
}

func (c *Client) ILLiadCancel(ctx context.Context, transactionNumber int) error {
	if transactionNumber < 1 {
		return errors.New("transaction number must be positive")
	}
	if err := c.ensureILLiadRegistered(ctx); err != nil {
		return err
	}
	_, _, err := c.illiadGET(ctx, fmt.Sprintf("%s?Action=21&Type=10&Value=%d", c.illiadBase, transactionNumber))
	return err
}

func (c *Client) ensureILLiadRegistered(ctx context.Context) error {
	_, _, registered, _, err := c.openILLiad(ctx)
	if err != nil {
		return err
	}
	if !registered {
		return &Error{
			Code:    "libraries_illiad_registration_required",
			Message: "USC ILLiad requires one-time New User Registration before submitting or viewing requests",
			URL:     proxyLoginURL(illiadTargetURL),
		}
	}
	return nil
}

func (c *Client) openILLiad(ctx context.Context) (body []byte, finalURL string, registered bool, username string, err error) {
	resp, err := c.authenticate(ctx, proxyLoginURL(illiadTargetURL), "")
	if err != nil {
		return nil, "", false, "", err
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, "", false, "", err
	}
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
		clean := *resp.Request.URL
		clean.RawQuery = ""
		clean.Fragment = ""
		c.illiadBase = clean.String()
	}
	if isILLiadNewUserRegistration(body) {
		return body, finalURL, false, extractHiddenInput(body, "Username"), nil
	}
	return body, finalURL, true, extractHiddenInput(body, "Username"), nil
}

func (c *Client) illiadGET(ctx context.Context, target string) ([]byte, string, error) {
	session, err := c.requireSession()
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	resp, err := session.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := resp.Header.Get("Location")
		if strings.Contains(loc, "/login") || strings.Contains(loc, "/logout") {
			return nil, "", &auth.SiteError{Site: auth.SiteLibraries, Err: auth.ErrSessionInvalid}
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("ILLiad: HTTP %d", resp.StatusCode)
	}
	return body, target, nil
}

func (c *Client) illiadPOST(ctx context.Context, target, referer string, form url.Values) ([]byte, string, error) {
	session, err := c.requireSession()
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := session.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := resp.Header.Get("Location")
		if loc != "" {
			base, _ := url.Parse(target)
			if next, err := base.Parse(loc); err == nil {
				return c.illiadGET(ctx, next.String())
			}
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("ILLiad submit: HTTP %d", resp.StatusCode)
	}
	return body, target, nil
}

func illiadViewForm(view string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(view)) {
	case "", "outstanding":
		return "62", nil
	case "delivered", "electronic", "pdfs":
		return "64", nil
	case "all":
		return "60", nil
	default:
		return "", fmt.Errorf("unknown ILLiad view %q (expected outstanding, delivered, or all)", view)
	}
}

func isILLiadNewUserRegistration(body []byte) bool {
	return bytes.Contains(body, []byte(`name="ILLiadForm" value="NewAuthRegistration"`)) ||
		bytes.Contains(body, []byte(`value="NewAuthRegistration"`)) ||
		bytes.Contains(body, []byte("New User Registration"))
}

func extractHiddenInput(body []byte, name string) string {
	doc := dom.Parse(body)
	for _, inp := range dom.FindAll(doc, dom.Tag("input")) {
		if strings.EqualFold(dom.Attr(inp, "name"), name) {
			return strings.TrimSpace(dom.Attr(inp, "value"))
		}
	}
	return ""
}

func findILLiadForm(doc *html.Node) *html.Node {
	for _, form := range dom.FindAll(doc, dom.Tag("form")) {
		action := strings.ToLower(dom.Attr(form, "action"))
		if strings.Contains(action, "illiad.dll") || dom.Attr(form, "method") != "" {
			return form
		}
	}
	return dom.FindFirst(doc, dom.Tag("form"))
}

func parseILLiadRequestsTable(body []byte, pageURL string) []ILLiadRequest {
	base, _ := url.Parse(pageURL)
	doc := dom.Parse(body)
	var requests []ILLiadRequest

	for _, table := range dom.FindAll(doc, dom.Tag("table")) {
		rows := dom.FindAll(table, dom.Tag("tr"))
		if len(rows) < 2 {
			continue
		}
		var headers []string
		for _, th := range dom.FindAll(rows[0], dom.Tag("th")) {
			headers = append(headers, strings.ToLower(dom.Text(th)))
		}
		if len(headers) == 0 {
			continue
		}
		for _, row := range rows[1:] {
			cells := dom.FindAll(row, dom.Tag("td"))
			if len(cells) == 0 {
				continue
			}
			var item ILLiadRequest
			for i, cell := range cells {
				text := dom.Text(cell)
				header := ""
				if i < len(headers) {
					header = headers[i]
				}
				for _, a := range dom.FindAll(cell, dom.Tag("a")) {
					href := dom.Attr(a, "href")
					if strings.Contains(href, "Form=75") && base != nil {
						if resolved, err := base.Parse(href); err == nil {
							item.PDFURL = resolved.String()
						}
					}
					if item.TransactionNumber == 0 && strings.Contains(href, "Value=") {
						if u, err := url.Parse(href); err == nil {
							if tn, err := strconv.Atoi(u.Query().Get("Value")); err == nil && tn > 0 {
								item.TransactionNumber = tn
							}
						}
					}
				}
				switch {
				case strings.Contains(header, "transaction") || header == "tn":
					if tn, err := strconv.Atoi(text); err == nil {
						item.TransactionNumber = tn
					}
				case strings.Contains(header, "type"):
					item.Type = text
				case strings.Contains(header, "title"):
					item.Title = text
				case strings.Contains(header, "author"):
					item.Author = text
				case strings.Contains(header, "status"):
					item.Status = text
				case strings.Contains(header, "date") || strings.Contains(header, "expires"):
					if item.Date == "" {
						item.Date = text
					}
				}
			}
			if item.TransactionNumber > 0 || item.Title != "" {
				requests = append(requests, item)
			}
		}
	}
	return requests
}

func parseILLiadDetail(body []byte, pageURL string, tn int) ILLiadRequestDetail {
	base, _ := url.Parse(pageURL)
	doc := dom.Parse(body)
	detail := ILLiadRequestDetail{
		TransactionNumber: tn,
		Fields:            map[string]string{},
	}
	for _, a := range dom.FindAll(doc, dom.Tag("a")) {
		href := dom.Attr(a, "href")
		if strings.Contains(href, "Form=75") && base != nil {
			if resolved, err := base.Parse(href); err == nil {
				detail.PDFURL = resolved.String()
				break
			}
		}
	}
	for _, row := range dom.FindAll(doc, dom.Tag("tr")) {
		th := dom.FindFirst(row, dom.Tag("th"))
		td := dom.FindFirst(row, dom.Tag("td"))
		if th != nil && td != nil {
			k := strings.TrimSuffix(dom.Text(th), ":")
			v := dom.Text(td)
			if k != "" && v != "" {
				detail.Fields[k] = v
			}
		}
	}
	return detail
}

func extractILLiadStatusMessage(body []byte) string {
	doc := dom.Parse(body)
	for _, node := range dom.FindAll(doc, func(n *html.Node) bool {
		if n.Data != "div" && n.Data != "span" && n.Data != "p" {
			return false
		}
		id := strings.ToLower(dom.Attr(n, "id"))
		class := strings.ToLower(dom.Attr(n, "class"))
		return id == "status" || strings.Contains(class, "status") || strings.Contains(class, "alert")
	}) {
		if text := dom.Text(node); text != "" {
			return text
		}
	}
	return ""
}

func isILLiadFormError(body []byte, statusMsg string) bool {
	lower := strings.ToLower(statusMsg)
	if strings.Contains(lower, "error") || strings.Contains(lower, "required") || strings.Contains(lower, "missing") {
		return true
	}
	return bytes.Contains(body, []byte("validation-error")) || bytes.Contains(body, []byte("statusError"))
}

func extractTransactionNumber(body []byte) int {
	if match := tnPattern.FindSubmatch(body); match != nil {
		if tn, err := strconv.Atoi(string(match[1])); err == nil {
			return tn
		}
	}
	return 0
}

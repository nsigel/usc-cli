package libraries

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type ResolveOptions struct {
	RecordID string
	DOI      string
	ISBN     string
	ISSN     string
	OpenURL  string
}

type ResolveResult struct {
	RecordID       string          `json:"record_id,omitempty"`
	Title          string          `json:"title,omitempty"`
	DOI            string          `json:"doi,omitempty"`
	ISBN           string          `json:"isbn,omitempty"`
	ISSN           string          `json:"issn,omitempty"`
	OpenAccess     bool            `json:"open_access,omitempty"`
	Holdings       []Holding       `json:"holdings,omitempty"`
	Links          []Link          `json:"links,omitempty"`
	OnlineServices []OnlineService `json:"online_services,omitempty"`
	ILLiadURL      string          `json:"illiad_url,omitempty"`
}

// Unexported Alma OpenURL XML wire types.

type uresolverResponse struct {
	ContextObject struct {
		Keys []uresolverKey `xml:"keys>key"`
	} `xml:"context_object"`
	Services []uresolverService `xml:"context_services>context_service"`
}

type uresolverService struct {
	ServiceType   string         `xml:"service_type,attr"`
	ResolutionURL string         `xml:"resolution_url"`
	Keys          []uresolverKey `xml:"keys>key"`
}

type uresolverKey struct {
	ID    string `xml:"id,attr"`
	Value string `xml:",chardata"`
}

var htmlTagPattern = regexp.MustCompile(`<[^>]+>`)

func (c *Client) Resolve(ctx context.Context, opts ResolveOptions) (ResolveResult, error) {
	recordID := strings.TrimSpace(opts.RecordID)
	doi := strings.TrimPrefix(strings.TrimSpace(opts.DOI), "https://doi.org/")
	doi = strings.TrimPrefix(doi, "http://doi.org/")
	doi = strings.TrimPrefix(doi, "doi:")
	isbn := strings.TrimSpace(opts.ISBN)
	issn := strings.TrimSpace(opts.ISSN)
	openURL := strings.TrimSpace(opts.OpenURL)

	if recordID == "" && doi == "" && isbn == "" && issn == "" && openURL == "" {
		return ResolveResult{}, errors.New("provide one of record ID, DOI, ISBN, ISSN, or OpenURL")
	}

	if recordID != "" {
		rec, err := c.Record(ctx, recordID)
		if err != nil {
			return ResolveResult{}, err
		}
		res := ResolveResult{
			RecordID:       rec.ID,
			Title:          rec.Title,
			DOI:            rec.Identifiers.DOI,
			OpenAccess:     rec.OpenAccess,
			Holdings:       rec.Holdings,
			Links:          rec.Links,
			OnlineServices: rec.OnlineServices,
			ILLiadURL:      rec.ILLiadURL,
		}
		if len(rec.Identifiers.ISBN) > 0 {
			res.ISBN = rec.Identifiers.ISBN[0]
		}
		if len(rec.Identifiers.ISSN) > 0 {
			res.ISSN = rec.Identifiers.ISSN[0]
		}
		return res, nil
	}

	targetOpenURL := openURL
	if targetOpenURL == "" {
		params := url.Values{}
		params.Set("ctx_enc", "info:ofi/enc:UTF-8")
		params.Set("ctx_ver", "Z39.88-2004")
		if doi != "" {
			params.Set("rft_id", "info:doi/"+doi)
		}
		if isbn != "" {
			params.Set("rft.isbn", isbn)
		}
		if issn != "" {
			params.Set("rft.issn", issn)
		}
		targetOpenURL = almaOpenURLBase + "?" + params.Encode()
	}

	ctoURL, err := toAlmaCTOURL(targetOpenURL)
	if err != nil {
		return ResolveResult{}, err
	}
	services, title, err := c.resolveAlmaOpenURLWithMeta(ctx, ctoURL)
	if err != nil {
		return ResolveResult{}, err
	}

	res := ResolveResult{
		Title:          title,
		DOI:            doi,
		ISBN:           isbn,
		ISSN:           issn,
		OnlineServices: services,
	}
	for _, svc := range services {
		if svc.Free {
			res.OpenAccess = true
			break
		}
	}
	illiadParams := url.Values{}
	illiadParams.Set("ctx_ver", "Z39.88-2004")
	if title != "" {
		illiadParams.Set("rft.title", title)
	}
	if doi != "" {
		illiadParams.Set("rft_id", "info:doi/"+doi)
	}
	if isbn != "" {
		illiadParams.Set("rft.isbn", isbn)
	}
	if issn != "" {
		illiadParams.Set("rft.issn", issn)
	}
	res.ILLiadURL = proxyLoginURL(illiadOpenURLBase + "?" + illiadParams.Encode())
	return res, nil
}

func almaCTOURLForRecord(rec Record, doc primoDoc) string {
	if rec.AlmaOpenURL != "" {
		if u, err := toAlmaCTOURL(rec.AlmaOpenURL); err == nil {
			return u
		}
	}
	if strings.HasPrefix(rec.ID, "alma") {
		mmsID := strings.TrimPrefix(rec.ID, "alma")
		if mmsID != "" {
			params := url.Values{}
			params.Set("rft.mms_id", mmsID)
			params.Set("svc_dat", "CTO")
			params.Set("response_type", "xml")
			return almaOpenURLBase + "?" + params.Encode()
		}
	}
	if rec.Identifiers.DOI != "" {
		params := url.Values{}
		params.Set("ctx_ver", "Z39.88-2004")
		params.Set("rft_id", "info:doi/"+rec.Identifiers.DOI)
		params.Set("svc_dat", "CTO")
		params.Set("response_type", "xml")
		return almaOpenURLBase + "?" + params.Encode()
	}
	if mms := firstString(doc.PNX.Control.SourceRecordID); mms != "" && doc.Context == "L" {
		params := url.Values{}
		params.Set("rft.mms_id", mms)
		params.Set("svc_dat", "CTO")
		params.Set("response_type", "xml")
		return almaOpenURLBase + "?" + params.Encode()
	}
	return ""
}

func toAlmaCTOURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid OpenURL %q", raw)
	}
	query := parsed.Query()
	query.Set("svc_dat", "CTO")
	query.Set("response_type", "xml")
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func (c *Client) resolveAlmaOpenURL(ctx context.Context, ctoURL string) ([]OnlineService, error) {
	services, _, err := c.resolveAlmaOpenURLWithMeta(ctx, ctoURL)
	return services, err
}

func (c *Client) resolveAlmaOpenURLWithMeta(ctx context.Context, ctoURL string) ([]OnlineService, string, error) {
	raw, err := c.getPublic(ctx, ctoURL, "application/xml, text/xml;q=0.9, */*;q=0.1", "libraries resolve")
	if err != nil {
		return nil, "", err
	}
	var wire uresolverResponse
	if err := xml.Unmarshal(raw, &wire); err != nil {
		return nil, "", fmt.Errorf("libraries resolve: decode XML: %w", err)
	}

	var title string
	for _, k := range wire.ContextObject.Keys {
		switch k.ID {
		case "rft.atitle":
			if v := strings.TrimSpace(k.Value); v != "" {
				title = v
			}
		case "rft.btitle", "rft.title":
			if title == "" {
				title = strings.TrimSpace(k.Value)
			}
		}
	}

	services := make([]OnlineService, 0, len(wire.Services))
	for _, svc := range wire.Services {
		resURL := strings.TrimSpace(svc.ResolutionURL)
		if resURL == "" {
			continue
		}
		item := OnlineService{
			ServiceType:   strings.TrimSpace(svc.ServiceType),
			ResolutionURL: resURL,
		}
		for _, k := range svc.Keys {
			switch k.ID {
			case "package_display_name":
				item.Provider = strings.TrimSpace(k.Value)
			case "Availability":
				item.Availability = cleanHTMLInline(k.Value)
			case "Is_free":
				item.Free = strings.TrimSpace(k.Value) == "1"
			}
		}
		if item.Provider == "" {
			item.Provider = item.ServiceType
		}
		services = append(services, item)
	}
	return services, title, nil
}

func cleanHTMLInline(s string) string {
	s = strings.ReplaceAll(s, "<br>", "; ")
	s = strings.ReplaceAll(s, "<br/>", "; ")
	s = strings.ReplaceAll(s, "<br />", "; ")
	s = htmlTagPattern.ReplaceAllString(s, "")
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ";"))
	return s
}

func mergeOnlineServices(existing, added []OnlineService) []OnlineService {
	seen := make(map[string]bool, len(existing))
	out := make([]OnlineService, 0, len(existing)+len(added))
	for _, s := range existing {
		if s.ResolutionURL != "" && !seen[s.ResolutionURL] {
			seen[s.ResolutionURL] = true
			out = append(out, s)
		}
	}
	for _, s := range added {
		if s.ResolutionURL != "" && !seen[s.ResolutionURL] {
			seen[s.ResolutionURL] = true
			out = append(out, s)
		}
	}
	return out
}

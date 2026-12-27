package libraries

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type SearchOptions struct {
	Query  string
	Scope  string // "everything" (default), "catalog", "articles"
	Type   string // optional resource type filter, e.g. "books", "articles", "journals"
	Limit  int    // default 10, max 50
	Offset int
	Sort   string // "rank" (default), "date_d", "date_a", "title"
}

type SearchResult struct {
	Query             string   `json:"query"`
	Scope             string   `json:"scope"`
	Total             int      `json:"total"`
	LocalTotal        int      `json:"local_total,omitempty"`
	CentralIndexTotal int      `json:"central_index_total,omitempty"`
	Offset            int      `json:"offset"`
	Limit             int      `json:"limit"`
	Records           []Record `json:"records"`
}

type Record struct {
	ID             string          `json:"id"`
	Context        string          `json:"context,omitempty"`
	Title          string          `json:"title"`
	Type           string          `json:"type,omitempty"`
	Creators       []string        `json:"creators,omitempty"`
	Date           string          `json:"date,omitempty"`
	Publisher      string          `json:"publisher,omitempty"`
	IsPartOf       string          `json:"is_part_of,omitempty"`
	Description    string          `json:"description,omitempty"`
	Subjects       []string        `json:"subjects,omitempty"`
	Language       string          `json:"language,omitempty"`
	Availability   []string        `json:"availability,omitempty"`
	OpenAccess     bool            `json:"open_access,omitempty"`
	Identifiers    Identifiers     `json:"identifiers,omitempty"`
	Holdings       []Holding       `json:"holdings,omitempty"`
	Links          []Link          `json:"links,omitempty"`
	OnlineServices []OnlineService `json:"online_services,omitempty"`
	AlmaOpenURL    string          `json:"alma_openurl,omitempty"`
	CatalogURL     string          `json:"catalog_url,omitempty"`
	ILLiadURL      string          `json:"illiad_url,omitempty"`
}

type Identifiers struct {
	DOI   string   `json:"doi,omitempty"`
	ISBN  []string `json:"isbn,omitempty"`
	ISSN  []string `json:"issn,omitempty"`
	EISSN []string `json:"eissn,omitempty"`
	OCLC  string   `json:"oclc,omitempty"`
	PMID  string   `json:"pmid,omitempty"`
}

type Holding struct {
	Library     string `json:"library,omitempty"`
	LibraryCode string `json:"library_code,omitempty"`
	Location    string `json:"location,omitempty"`
	CallNumber  string `json:"call_number,omitempty"`
	Status      string `json:"status,omitempty"`
}

type Link struct {
	Kind  string `json:"kind"`
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
	Free  bool   `json:"free,omitempty"`
}

type OnlineService struct {
	Provider      string `json:"provider"`
	ServiceType   string `json:"service_type,omitempty"`
	Availability  string `json:"availability,omitempty"`
	Free          bool   `json:"free,omitempty"`
	ResolutionURL string `json:"resolution_url"`
}

// Unexported Primo VE wire types.

type primoSearchResponse struct {
	Info struct {
		Total             int `json:"total"`
		TotalResultsLocal int `json:"totalResultsLocal"`
		TotalResultsPC    int `json:"totalResultsPC"`
	} `json:"info"`
	Docs []primoDoc `json:"docs"`
}

type primoDoc struct {
	Context  string        `json:"context"`
	PNX      primoPNX      `json:"pnx"`
	Delivery primoDelivery `json:"delivery"`
}

type primoPNX struct {
	Control struct {
		RecordID       []string `json:"recordid"`
		SourceRecordID []string `json:"sourcerecordid"`
	} `json:"control"`
	Display struct {
		Title        []string `json:"title"`
		Type         []string `json:"type"`
		Creator      []string `json:"creator"`
		Contributor  []string `json:"contributor"`
		CreationDate []string `json:"creationdate"`
		Publisher    []string `json:"publisher"`
		IsPartOf     []string `json:"ispartof"`
		Description  []string `json:"description"`
		Subject      []string `json:"subject"`
		Language     []string `json:"language"`
		Identifier   []string `json:"identifier"`
		OA           []string `json:"oa"`
	} `json:"display"`
	Addata struct {
		DOI    []string `json:"doi"`
		ISBN   []string `json:"isbn"`
		ISSN   []string `json:"issn"`
		EISSN  []string `json:"eissn"`
		PMID   []string `json:"pmid"`
		OCLCID []string `json:"oclcid"`
		JTitle []string `json:"jtitle"`
		BTitle []string `json:"btitle"`
		ATitle []string `json:"atitle"`
		Date   []string `json:"date"`
		Volume []string `json:"volume"`
		Issue  []string `json:"issue"`
		SPage  []string `json:"spage"`
		EPage  []string `json:"epage"`
		Pages  []string `json:"pages"`
		OA     []string `json:"oa"`
	} `json:"addata"`
	Links map[string][]string `json:"links"`
}

type primoDelivery struct {
	Availability []string `json:"availability"`
	AlmaOpenURL  string   `json:"almaOpenurl"`
	Holding      []struct {
		MainLocation       string `json:"mainLocation"`
		LibraryCode        string `json:"libraryCode"`
		SubLocation        string `json:"subLocation"`
		CallNumber         string `json:"callNumber"`
		AvailabilityStatus string `json:"availabilityStatus"`
	} `json:"holding"`
	ElectronicServices []struct {
		ServiceURL   string `json:"serviceUrl"`
		PackageName  string `json:"packageName"`
		ServiceType  string `json:"serviceType"`
		Availability string `json:"availability"`
	} `json:"electronicServices"`
}

func (c *Client) Search(ctx context.Context, opts SearchOptions) (SearchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return SearchResult{}, errors.New("search query is required")
	}
	scopeName, tab, scope, err := resolveScope(opts.Scope)
	if err != nil {
		return SearchResult{}, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	sortBy := opts.Sort
	if sortBy == "" {
		sortBy = "rank"
	}

	params := url.Values{}
	params.Set("vid", primoVID)
	params.Set("tab", tab)
	params.Set("scope", scope)
	params.Set("q", "any,contains,"+query)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))
	params.Set("sort", sortBy)
	if t := strings.TrimSpace(opts.Type); t != "" {
		params.Set("qInclude", "facet_rtype,exact,"+t)
	}

	raw, err := c.getPublic(ctx, primoBaseURL+"/primaws/rest/pub/pnxs?"+params.Encode(), "application/json", "libraries search")
	if err != nil {
		return SearchResult{}, err
	}
	var wire primoSearchResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return SearchResult{}, fmt.Errorf("libraries search: decode response: %w", err)
	}

	records := make([]Record, 0, len(wire.Docs))
	for _, doc := range wire.Docs {
		records = append(records, parsePrimoDoc(doc))
	}
	return SearchResult{
		Query:             query,
		Scope:             scopeName,
		Total:             max(0, wire.Info.Total),
		LocalTotal:        max(0, wire.Info.TotalResultsLocal),
		CentralIndexTotal: max(0, wire.Info.TotalResultsPC),
		Offset:            offset,
		Limit:             limit,
		Records:           records,
	}, nil
}

func (c *Client) Record(ctx context.Context, recordID string) (Record, error) {
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return Record{}, errors.New("record ID is required")
	}

	var doc *primoDoc
	if strings.HasPrefix(recordID, "alma") {
		raw, err := c.getPublic(ctx, primoBaseURL+"/primaws/rest/pub/pnxs/L/"+url.PathEscape(recordID)+"?vid="+url.QueryEscape(primoVID), "application/json", "libraries record")
		if err == nil {
			var parsed primoDoc
			if json.Unmarshal(raw, &parsed) == nil && firstString(parsed.PNX.Control.RecordID) != "" {
				doc = &parsed
			}
		}
	}
	if doc == nil {
		params := url.Values{}
		params.Set("vid", primoVID)
		params.Set("tab", "Everything")
		params.Set("scope", "MyInst_and_CI")
		params.Set("q", "rid,exact,"+recordID)
		params.Set("limit", "1")
		raw, err := c.getPublic(ctx, primoBaseURL+"/primaws/rest/pub/pnxs?"+params.Encode(), "application/json", "libraries record")
		if err != nil {
			return Record{}, err
		}
		var wire primoSearchResponse
		if err := json.Unmarshal(raw, &wire); err != nil {
			return Record{}, fmt.Errorf("libraries record: decode response: %w", err)
		}
		if len(wire.Docs) == 0 {
			return Record{}, &Error{Code: "libraries_record_not_found", Message: fmt.Sprintf("record %q not found", recordID)}
		}
		doc = &wire.Docs[0]
	}

	record := parsePrimoDoc(*doc)

	// Enrich with Alma OpenURL electronic services when available.
	if openURL := almaCTOURLForRecord(record, *doc); openURL != "" {
		if services, err := c.resolveAlmaOpenURL(ctx, openURL); err == nil && len(services) > 0 {
			record.OnlineServices = mergeOnlineServices(record.OnlineServices, services)
		}
	}
	return record, nil
}

func resolveScope(scope string) (name, tab, primoScope string, err error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", "everything":
		return "everything", "Everything", "MyInst_and_CI", nil
	case "catalog", "local":
		return "catalog", "LibraryCatalog", "MyInstitution", nil
	case "articles", "cdi":
		return "articles", "CentralIndex", "CentralIndex", nil
	default:
		return "", "", "", fmt.Errorf("unknown scope %q (expected everything, catalog, or articles)", scope)
	}
}

func parsePrimoDoc(doc primoDoc) Record {
	id := firstString(doc.PNX.Control.RecordID)
	title := strings.TrimSpace(firstString(doc.PNX.Display.Title))
	creators := splitCreators(doc.PNX.Display.Creator)
	if len(creators) == 0 {
		creators = splitCreators(doc.PNX.Display.Contributor)
	}
	date := firstString(doc.PNX.Display.CreationDate)
	if date == "" {
		date = firstString(doc.PNX.Addata.Date)
	}
	ids := extractIdentifiers(doc.PNX)
	oa := containsIgnoreCase(doc.PNX.Display.OA, "free_for_read") || containsIgnoreCase(doc.PNX.Addata.OA, "free_for_read")

	holdings := make([]Holding, 0, len(doc.Delivery.Holding))
	for _, h := range doc.Delivery.Holding {
		holdings = append(holdings, Holding{
			Library:     strings.TrimSpace(h.MainLocation),
			LibraryCode: strings.TrimSpace(h.LibraryCode),
			Location:    strings.TrimSpace(h.SubLocation),
			CallNumber:  strings.TrimSpace(h.CallNumber),
			Status:      strings.TrimSpace(h.AvailabilityStatus),
		})
	}

	services := make([]OnlineService, 0, len(doc.Delivery.ElectronicServices))
	for _, es := range doc.Delivery.ElectronicServices {
		if strings.TrimSpace(es.ServiceURL) == "" {
			continue
		}
		services = append(services, OnlineService{
			Provider:      strings.TrimSpace(es.PackageName),
			ServiceType:   strings.TrimSpace(es.ServiceType),
			Availability:  strings.TrimSpace(es.Availability),
			ResolutionURL: strings.TrimSpace(es.ServiceURL),
		})
	}

	links := extractPrimoLinks(doc.PNX.Links)

	rec := Record{
		ID:             id,
		Context:        doc.Context,
		Title:          title,
		Type:           firstString(doc.PNX.Display.Type),
		Creators:       creators,
		Date:           date,
		Publisher:      strings.TrimSpace(firstString(doc.PNX.Display.Publisher)),
		IsPartOf:       strings.TrimSpace(firstString(doc.PNX.Display.IsPartOf)),
		Description:    strings.TrimSpace(firstString(doc.PNX.Display.Description)),
		Subjects:       splitSubjects(doc.PNX.Display.Subject),
		Language:       firstString(doc.PNX.Display.Language),
		Availability:   doc.Delivery.Availability,
		OpenAccess:     oa,
		Identifiers:    ids,
		Holdings:       holdings,
		Links:          links,
		OnlineServices: services,
		AlmaOpenURL:    strings.TrimSpace(doc.Delivery.AlmaOpenURL),
	}
	if id != "" {
		ctxParam := doc.Context
		if ctxParam == "" {
			if strings.HasPrefix(id, "alma") {
				ctxParam = "L"
			} else {
				ctxParam = "PC"
			}
		}
		rec.CatalogURL = fmt.Sprintf("%s/discovery/fulldisplay?docid=%s&context=%s&vid=%s",
			primoBaseURL, url.QueryEscape(id), url.QueryEscape(ctxParam), url.QueryEscape(primoVID))
	}
	rec.ILLiadURL = buildILLiadOpenURL(rec, doc.PNX)
	return rec
}

func extractIdentifiers(pnx primoPNX) Identifiers {
	ids := Identifiers{
		DOI:   strings.TrimSpace(firstString(pnx.Addata.DOI)),
		ISBN:  dedupeStrings(pnx.Addata.ISBN),
		ISSN:  dedupeStrings(pnx.Addata.ISSN),
		EISSN: dedupeStrings(pnx.Addata.EISSN),
		PMID:  strings.TrimSpace(firstString(pnx.Addata.PMID)),
		OCLC:  strings.TrimSpace(firstString(pnx.Addata.OCLCID)),
	}
	for _, raw := range pnx.Display.Identifier {
		for _, segment := range strings.Split(raw, ";") {
			segment = strings.TrimSpace(segment)
			if strings.Contains(segment, "$$C") && strings.Contains(segment, "$$V") {
				kind, val := parseSubfields(segment)
				switch strings.ToUpper(kind) {
				case "ISBN":
					ids.ISBN = appendUnique(ids.ISBN, val)
				case "ISSN":
					ids.ISSN = appendUnique(ids.ISSN, val)
				case "DOI":
					if ids.DOI == "" {
						ids.DOI = val
					}
				case "OCLC":
					if ids.OCLC == "" {
						ids.OCLC = val
					}
				}
				continue
			}
			key, val, ok := strings.Cut(segment, ":")
			if !ok {
				continue
			}
			val = strings.TrimSpace(val)
			switch strings.ToUpper(strings.TrimSpace(key)) {
			case "DOI":
				if ids.DOI == "" {
					ids.DOI = val
				}
			case "ISBN":
				ids.ISBN = appendUnique(ids.ISBN, val)
			case "ISSN":
				ids.ISSN = appendUnique(ids.ISSN, val)
			case "EISSN":
				ids.EISSN = appendUnique(ids.EISSN, val)
			case "PMID":
				if ids.PMID == "" {
					ids.PMID = val
				}
			}
		}
	}
	return ids
}

func parseSubfields(s string) (code, val string) {
	parts := strings.Split(s, "$$")
	for _, p := range parts {
		if len(p) < 2 {
			continue
		}
		switch p[0] {
		case 'C':
			code = strings.TrimSpace(p[1:])
		case 'V':
			val = strings.TrimSpace(p[1:])
		}
	}
	return code, val
}

func extractPrimoLinks(raw map[string][]string) []Link {
	if len(raw) == 0 {
		return nil
	}
	var links []Link
	seen := map[string]bool{}
	order := []struct {
		key  string
		kind string
	}{
		{"linkunpaywall", "unpaywall"},
		{"linktorsrc", "fulltext"},
		{"backlink", "backlink"},
	}
	for _, item := range order {
		for _, entry := range raw[item.key] {
			link, ok := parsePrimoLinkEntry(entry, item.kind)
			if !ok || seen[link.URL] {
				continue
			}
			seen[link.URL] = true
			links = append(links, link)
		}
	}
	return links
}

func parsePrimoLinkEntry(entry, kind string) (Link, bool) {
	var link Link
	link.Kind = kind
	for _, p := range strings.Split(entry, "$$") {
		if len(p) < 2 {
			continue
		}
		switch p[0] {
		case 'U':
			link.URL = strings.TrimSpace(p[1:])
		case 'D', 'G':
			if link.Label == "" {
				link.Label = strings.TrimSpace(p[1:])
			}
		case 'H':
			if strings.EqualFold(strings.TrimSpace(p[1:]), "free_for_read") {
				link.Free = true
			}
		}
	}
	if link.URL == "" || (!strings.HasPrefix(link.URL, "http://") && !strings.HasPrefix(link.URL, "https://")) {
		return Link{}, false
	}
	return link, true
}

func buildILLiadOpenURL(rec Record, pnx primoPNX) string {
	params := url.Values{}
	params.Set("ctx_ver", "Z39.88-2004")
	genre := "article"
	switch strings.ToLower(rec.Type) {
	case "book", "ebook":
		genre = "book"
	case "book_chapter":
		genre = "bookitem"
	}
	params.Set("rft.genre", genre)
	if genre == "book" {
		if rec.Title != "" {
			params.Set("rft.btitle", rec.Title)
		}
	} else {
		if atitle := firstString(pnx.Addata.ATitle); atitle != "" {
			params.Set("rft.atitle", atitle)
		} else if rec.Title != "" {
			params.Set("rft.atitle", rec.Title)
		}
		if jtitle := firstString(pnx.Addata.JTitle); jtitle != "" {
			params.Set("rft.jtitle", jtitle)
		} else if btitle := firstString(pnx.Addata.BTitle); btitle != "" {
			params.Set("rft.btitle", btitle)
		}
	}
	if len(rec.Creators) > 0 {
		params.Set("rft.au", rec.Creators[0])
	}
	if rec.Date != "" {
		params.Set("rft.date", rec.Date)
	}
	if v := firstString(pnx.Addata.Volume); v != "" {
		params.Set("rft.volume", v)
	}
	if v := firstString(pnx.Addata.Issue); v != "" {
		params.Set("rft.issue", v)
	}
	if v := firstString(pnx.Addata.SPage); v != "" {
		params.Set("rft.spage", v)
	}
	if v := firstString(pnx.Addata.EPage); v != "" {
		params.Set("rft.epage", v)
	}
	if v := firstString(pnx.Addata.Pages); v != "" {
		params.Set("rft.pages", v)
	}
	if rec.Identifiers.DOI != "" {
		params.Set("rft_id", "info:doi/"+rec.Identifiers.DOI)
	}
	if len(rec.Identifiers.ISBN) > 0 {
		params.Set("rft.isbn", rec.Identifiers.ISBN[0])
	}
	if len(rec.Identifiers.ISSN) > 0 {
		params.Set("rft.issn", rec.Identifiers.ISSN[0])
	}
	if rec.Publisher != "" {
		params.Set("rft.pub", rec.Publisher)
	}
	if len(rec.Holdings) > 0 && rec.Holdings[0].CallNumber != "" {
		params.Set("CallNumber", rec.Holdings[0].CallNumber)
	}
	return proxyLoginURL(illiadOpenURLBase + "?" + params.Encode())
}

func firstString(values []string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func splitCreators(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ";") {
			if idx := strings.Index(part, "$$"); idx >= 0 {
				part = part[:idx]
			}
			if cleaned := strings.TrimSpace(part); cleaned != "" {
				out = appendUnique(out, cleaned)
			}
		}
	}
	return out
}

func splitSubjects(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ";") {
			if cleaned := strings.TrimSpace(part); cleaned != "" {
				out = appendUnique(out, cleaned)
			}
		}
	}
	return out
}

func dedupeStrings(values []string) []string {
	var out []string
	for _, v := range values {
		if cleaned := strings.TrimSpace(v); cleaned != "" {
			out = appendUnique(out, cleaned)
		}
	}
	return out
}

func appendUnique(list []string, val string) []string {
	if val == "" {
		return list
	}
	for _, existing := range list {
		if existing == val {
			return list
		}
	}
	return append(list, val)
}

func containsIgnoreCase(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}

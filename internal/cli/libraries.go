package cli

import (
	"strings"

	"github.com/nsigel/usc-cli/libraries"
	"github.com/spf13/cobra"
)

func librariesCommand() *cobra.Command {
	return group("libraries", "Search USC Libraries, download PDFs, and manage ILLiad Scan & Deliver requests",
		librariesSearchCommand(),
		librariesRecordCommand(),
		librariesResolveCommand(),
		librariesDownloadCommand(),
		librariesILLiadCommand(),
	)
}

func librariesSearchCommand() *cobra.Command {
	var scope, resourceType, sortBy string
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "search QUERY",
		Short: "Search the USC Libraries catalog and electronic collections",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := libraries.NewPublic().Search(cmd.Context(), libraries.SearchOptions{
				Query:  args[0],
				Scope:  scope,
				Type:   resourceType,
				Limit:  limit,
				Offset: offset,
				Sort:   sortBy,
			})
			if err != nil {
				return err
			}
			return writeJSON(cmd, result)
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "everything", "search scope: everything, catalog, or articles")
	cmd.Flags().StringVar(&resourceType, "type", "", "filter by resource type (e.g. books, articles, journals, dissertations)")
	cmd.Flags().IntVar(&limit, "limit", 10, "maximum number of results (1-50)")
	cmd.Flags().IntVar(&offset, "offset", 0, "result offset for pagination")
	cmd.Flags().StringVar(&sortBy, "sort", "rank", "sort order: rank, date_d, date_a, or title")
	return cmd
}

func librariesRecordCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "record RECORD_ID",
		Short: "Show metadata, physical holdings, and online full-text links for a catalog record",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			record, err := libraries.NewPublic().Record(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeJSON(cmd, record)
		},
	}
}

func librariesResolveCommand() *cobra.Command {
	var recordID, doi, isbn, issn, openURL string
	cmd := &cobra.Command{
		Use:   "resolve",
		Short: "Resolve USC Libraries online full-text links for a record, DOI, ISBN, ISSN, or OpenURL",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			result, err := libraries.NewPublic().Resolve(cmd.Context(), libraries.ResolveOptions{
				RecordID: recordID,
				DOI:      doi,
				ISBN:     isbn,
				ISSN:     issn,
				OpenURL:  openURL,
			})
			if err != nil {
				return err
			}
			return writeJSON(cmd, result)
		},
	}
	cmd.Flags().StringVar(&recordID, "record", "", "Primo record ID (e.g. alma... or cdi_...)")
	cmd.Flags().StringVar(&doi, "doi", "", "Digital Object Identifier (DOI)")
	cmd.Flags().StringVar(&isbn, "isbn", "", "ISBN")
	cmd.Flags().StringVar(&issn, "issn", "", "ISSN")
	cmd.Flags().StringVar(&openURL, "openurl", "", "Alma OpenURL")
	return cmd
}

func librariesDownloadCommand() *cobra.Command {
	var output, filename string
	var proxy, raw bool
	cmd := &cobra.Command{
		Use:   "download TARGET",
		Short: "Download a PDF or electronic item from a URL, DOI, or catalog record ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			meta, body, err := client.Download(cmd.Context(), args[0], libraries.DownloadOptions{
				Proxy: proxy,
				Raw:   raw,
			})
			if err != nil {
				return err
			}
			defer body.Close()
			name := filename
			if strings.TrimSpace(name) == "" {
				name = meta.Filename
			}
			savedPath, err := saveDownload(output, safeFileName(name), body)
			if err != nil {
				return err
			}
			return writeJSON(cmd, map[string]any{
				"path":         savedPath,
				"final_url":    meta.FinalURL,
				"content_type": meta.ContentType,
				"proxied":      meta.Proxied,
			})
		},
	}
	cmd.Flags().StringVar(&output, "output", ".", "directory for the downloaded file")
	cmd.Flags().StringVar(&filename, "filename", "", "override the downloaded filename")
	cmd.Flags().BoolVar(&proxy, "proxy", false, "route a direct URL through USC EZproxy")
	cmd.Flags().BoolVar(&raw, "raw", false, "save the response directly without requiring a PDF")
	return cmd
}

func librariesILLiadCommand() *cobra.Command {
	return group("illiad", "Manage USC Libraries ILLiad Scan & Deliver and Interlibrary Loan requests",
		librariesILLiadStatusCommand(),
		librariesILLiadRequestsCommand(),
		librariesILLiadRequestCommand(),
		librariesILLiadDownloadCommand(),
		librariesILLiadSubmitCommand(),
		librariesILLiadCancelCommand(),
	)
}

func librariesILLiadStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check USC ILLiad access and registration status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			status, err := client.ILLiadStatus(cmd.Context())
			if err != nil {
				return err
			}
			return writeJSON(cmd, status)
		},
	}
}

func librariesILLiadRequestsCommand() *cobra.Command {
	var view string
	cmd := &cobra.Command{
		Use:   "requests",
		Short: "List ILLiad Scan & Deliver and Interlibrary Loan requests",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			requests, err := client.ILLiadRequests(cmd.Context(), view)
			if err != nil {
				return err
			}
			return writeJSON(cmd, requests)
		},
	}
	cmd.Flags().StringVar(&view, "view", "outstanding", "request list view: outstanding, delivered, or all")
	return cmd
}

func librariesILLiadRequestCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "request TRANSACTION_ID",
		Short: "Show details for a single ILLiad request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tn, err := positiveID(args[0], "TRANSACTION_ID")
			if err != nil {
				return err
			}
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			detail, err := client.ILLiadRequestDetail(cmd.Context(), tn)
			if err != nil {
				return err
			}
			return writeJSON(cmd, detail)
		},
	}
}

func librariesILLiadDownloadCommand() *cobra.Command {
	var output, filename string
	cmd := &cobra.Command{
		Use:   "download TRANSACTION_ID",
		Short: "Download an electronically delivered PDF from ILLiad",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tn, err := positiveID(args[0], "TRANSACTION_ID")
			if err != nil {
				return err
			}
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			meta, body, err := client.ILLiadDownload(cmd.Context(), tn)
			if err != nil {
				return err
			}
			defer body.Close()
			name := filename
			if strings.TrimSpace(name) == "" {
				name = meta.Filename
			}
			savedPath, err := saveDownload(output, safeFileName(name), body)
			if err != nil {
				return err
			}
			return writeJSON(cmd, map[string]any{
				"transaction_number": tn,
				"path":               savedPath,
				"content_type":       meta.ContentType,
			})
		},
	}
	cmd.Flags().StringVar(&output, "output", ".", "directory for the downloaded PDF")
	cmd.Flags().StringVar(&filename, "filename", "", "override the downloaded filename")
	return cmd
}

func librariesILLiadSubmitCommand() *cobra.Command {
	var opts libraries.ILLiadSubmitOptions
	var recordID string
	cmd := &cobra.Command{
		Use:   "submit",
		Short: "Submit a Scan & Deliver or Interlibrary Loan request through ILLiad",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			if strings.TrimSpace(recordID) != "" {
				rec, err := client.Record(cmd.Context(), recordID)
				if err != nil {
					return err
				}
				if opts.Title == "" {
					opts.Title = rec.Title
				}
				if opts.Author == "" && len(rec.Creators) > 0 {
					opts.Author = rec.Creators[0]
				}
				if opts.Year == "" {
					opts.Year = rec.Date
				}
				if opts.Publisher == "" {
					opts.Publisher = rec.Publisher
				}
				if opts.DOI == "" {
					opts.DOI = rec.Identifiers.DOI
				}
				if opts.ISSN == "" {
					if len(rec.Identifiers.ISSN) > 0 {
						opts.ISSN = rec.Identifiers.ISSN[0]
					} else if len(rec.Identifiers.ISBN) > 0 {
						opts.ISSN = rec.Identifiers.ISBN[0]
					}
				}
				if opts.CallNumber == "" && len(rec.Holdings) > 0 {
					opts.CallNumber = rec.Holdings[0].CallNumber
				}
			}
			result, err := client.ILLiadSubmit(cmd.Context(), opts)
			if err != nil {
				return err
			}
			return writeJSON(cmd, result)
		},
	}
	cmd.Flags().StringVar(&opts.Type, "type", "", "request type: article, chapter, or book")
	cmd.Flags().StringVar(&opts.Title, "title", "", "journal title (for article) or book title (for chapter/book)")
	cmd.Flags().StringVar(&opts.ArticleTitle, "article-title", "", "article or chapter title")
	cmd.Flags().StringVar(&opts.Author, "author", "", "author name")
	cmd.Flags().StringVar(&opts.Volume, "volume", "", "volume number")
	cmd.Flags().StringVar(&opts.Issue, "issue", "", "issue number")
	cmd.Flags().StringVar(&opts.Year, "year", "", "publication year or date")
	cmd.Flags().StringVar(&opts.Pages, "pages", "", "inclusive page range (e.g. 12-45)")
	cmd.Flags().StringVar(&opts.ISSN, "issn", "", "ISSN or ISBN")
	cmd.Flags().StringVar(&opts.DOI, "doi", "", "DOI")
	cmd.Flags().StringVar(&opts.CallNumber, "call-number", "", "USC call number for Scan & Deliver")
	cmd.Flags().StringVar(&opts.Publisher, "publisher", "", "publisher name")
	cmd.Flags().StringVar(&opts.NotWantedAfter, "not-wanted-after", "", "expiration date (MM/DD/YYYY)")
	cmd.Flags().StringVar(&opts.Notes, "notes", "", "additional notes for library staff")
	cmd.Flags().StringVar(&recordID, "record", "", "prefill citation fields from a Primo record ID")
	return cmd
}

func librariesILLiadCancelCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "cancel TRANSACTION_ID",
		Short: "Cancel a pending ILLiad request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tn, err := positiveID(args[0], "TRANSACTION_ID")
			if err != nil {
				return err
			}
			client, err := openLibraries()
			if err != nil {
				return err
			}
			defer client.Close()
			if err := client.ILLiadCancel(cmd.Context(), tn); err != nil {
				return err
			}
			return writeJSON(cmd, map[string]any{
				"transaction_number": tn,
				"cancelled":          true,
			})
		},
	}
}

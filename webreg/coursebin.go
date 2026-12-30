package webreg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nsigel/usc-cli/internal/dom"
	http "github.com/saucesteals/fhttp"
	"golang.org/x/net/html"
)

// CourseBin is a term's myCourseBin: courses the student is planning or
// registered in, each section with its schedule/registration state.
type CourseBin struct {
	Term               string   `json:"term"`
	RegisteredSections int      `json:"registered_sections"`
	ScheduledSections  int      `json:"scheduled_sections"`
	AsOf               string   `json:"as_of,omitempty"`
	Courses            []Course `json:"courses"`
}

// CourseBin reads a term's course bin.
func (c *Client) CourseBin(ctx context.Context, term string) (*CourseBin, error) {
	_, document, err := c.termPage(ctx, term, "/CourseBin", "/Departments")
	if err != nil {
		return nil, err
	}
	status := dom.FindFirst(document, dom.Class("span", "mycbstat"))
	if status == nil {
		return nil, errors.New("WebReg course bin page has an unexpected layout")
	}
	counts := dom.FindAll(status, dom.Class("span", "courseBinStat"))
	if len(counts) != 2 {
		return nil, errors.New("WebReg course bin page has an unexpected layout")
	}
	registeredSections, err := strconv.Atoi(text(counts[0]))
	if err != nil {
		return nil, fmt.Errorf("WebReg course bin registered count: %w", err)
	}
	scheduledSections, err := strconv.Atoi(text(counts[1]))
	if err != nil {
		return nil, fmt.Errorf("WebReg course bin scheduled count: %w", err)
	}
	courses, err := parseCourses(document)
	if err != nil {
		return nil, err
	}
	parsedRegistered, parsedScheduled := 0, 0
	for _, course := range courses {
		for _, section := range course.Sections {
			if section.CourseBin == nil {
				return nil, fmt.Errorf("WebReg course bin section %s is missing registration state", section.ID)
			}
			if section.CourseBin.Registered {
				parsedRegistered++
			} else if section.CourseBin.Scheduled {
				parsedScheduled++
			}
		}
	}
	if parsedRegistered != registeredSections {
		return nil, fmt.Errorf("WebReg course bin reports %d registered sections, but %d were parsed", registeredSections, parsedRegistered)
	}
	if parsedScheduled != scheduledSections {
		return nil, fmt.Errorf("WebReg course bin reports %d scheduled sections, but %d were parsed", scheduledSections, parsedScheduled)
	}
	bin := &CourseBin{
		Term:               term,
		RegisteredSections: registeredSections,
		ScheduledSections:  scheduledSections,
		Courses:            courses,
	}
	if _, asOf, ok := strings.Cut(text(status), "(As of "); ok {
		bin.AsOf = strings.TrimSuffix(asOf, ")")
	}
	return bin, nil
}

// Section returns the course-bin section with id, or an error if it is not
// in the bin.
func (b *CourseBin) Section(id string) (*Section, error) {
	for courseIndex := range b.Courses {
		for sectionIndex := range b.Courses[courseIndex].Sections {
			if section := &b.Courses[courseIndex].Sections[sectionIndex]; section.ID == id {
				return section, nil
			}
		}
	}
	return nil, fmt.Errorf("section %s is not in the %s course bin", id, b.Term)
}

// Add places a section in the course bin. It does not register; schedule the
// section and submit checkout to register. Safe to call concurrently.
func (c *Client) Add(ctx context.Context, term string, sectionID string) error {
	if err := validTerm(term); err != nil {
		return err
	}
	add := func() (string, error) {
		token, err := c.token(ctx, term)
		if err != nil {
			return "", err
		}
		form := url.Values{"submit": {"Add"}, tokenField: {token}, "X-Requested-With": {"XMLHttpRequest"}}
		_, err = c.postAJAX(ctx, sectionPath(term, sectionID, "add"), form, "/Courses")
		return token, err
	}
	hadCachedToken := c.cachedRequestToken() != ""
	usedToken, err := add()
	var rejected *Error
	if hadCachedToken && errors.As(err, &rejected) && rejected.Status == http.StatusBadRequest {
		// ASP.NET Core answers a token it no longer accepts with 400.
		c.mu.Lock()
		if c.requestVerificationToken == usedToken {
			c.requestVerificationToken = ""
		}
		c.mu.Unlock()
		_, err = add()
	}
	return err
}

// Schedule marks a course-bin section to be registered at checkout, or keeps
// a registered section from being dropped. Safe to call concurrently.
func (c *Client) Schedule(ctx context.Context, term string, sectionID string) error {
	return c.sectionAction(ctx, term, sectionID, "schedule")
}

// Unschedule removes a section from the planned schedule. A registered
// section that is unscheduled is dropped when checkout is submitted. Safe to
// call concurrently.
func (c *Client) Unschedule(ctx context.Context, term string, sectionID string) error {
	return c.sectionAction(ctx, term, sectionID, "un-schedule")
}

// Remove deletes an unscheduled, unregistered section from the course bin.
// Safe to call concurrently.
func (c *Client) Remove(ctx context.Context, term string, sectionID string) error {
	return c.sectionAction(ctx, term, sectionID, "remove")
}

func (c *Client) sectionAction(ctx context.Context, term string, sectionID string, action string) error {
	if err := validTerm(term); err != nil {
		return err
	}
	_, err := c.postAJAX(ctx, sectionPath(term, sectionID, action), url.Values{"X-Requested-With": {"XMLHttpRequest"}}, "/CourseBin")
	return err
}

func sectionPath(term string, sectionID string, action string) string {
	return "/api/section/" + url.PathEscape(term) + "/" + url.PathEscape(sectionID) + "/" + action
}

// SetGradeOption changes a course-bin section's grade option to code, one of
// the section's GradeOption.Choices (for example L, PN, or V). Unregistered
// sections change immediately; registered sections submit a change request
// that takes effect when checkout is submitted. It returns WebReg's response,
// such as "Updated-PN".
func (c *Client) SetGradeOption(ctx context.Context, term string, sectionID string, code string) (string, error) {
	bin, err := c.CourseBin(ctx, term)
	if err != nil {
		return "", err
	}
	section, err := bin.Section(sectionID)
	if err != nil {
		return "", err
	}
	option := section.GradeOption
	if option == nil || option.path == "" || option.field == "" {
		return "", fmt.Errorf("section %s has no changeable grade option", sectionID)
	}
	valid := false
	for _, choice := range option.Choices {
		valid = valid || strings.EqualFold(choice.Code, code)
		if strings.EqualFold(choice.Code, code) {
			code = choice.Code
		}
	}
	if !valid {
		return "", fmt.Errorf("grade option %q is not offered for section %s", code, sectionID)
	}
	form := url.Values{option.field: {code}, tokenField: {option.token}, "X-Requested-With": {"XMLHttpRequest"}}
	data, err := c.postAJAX(ctx, option.path, form, "/CourseBin")
	if err != nil {
		return "", err
	}
	return text(dom.Parse(data)), nil
}

func (c *Client) token(ctx context.Context, term string) (string, error) {
	if token := c.cachedRequestToken(); token != "" {
		return token, nil
	}
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if token := c.cachedRequestToken(); token != "" {
		return token, nil
	}
	for _, path := range []string{"/CourseBin", "/Checkout"} {
		if _, _, err := c.termPage(ctx, term, path, "/Departments"); err != nil {
			return "", err
		}
		if token := c.cachedRequestToken(); token != "" {
			return token, nil
		}
	}
	return "", errors.New("WebReg did not provide a request verification token")
}

func (c *Client) rememberRequestToken(document *html.Node) {
	if token := requestToken(document); token != "" {
		c.setRequestToken(token)
	}
}

// calendarDataMarker precedes the events embedded in the calendar page's
// scheduler widget configuration.
const calendarDataMarker = `"data":{"Data":`

// CalendarEvent is one meeting or blocked time on myCalendar. Status is
// Scheduled, Registered, Blocked, or Conflicted.
type CalendarEvent struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	SectionID string    `json:"section_id,omitempty"`
	Status    string    `json:"status"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
}

// Calendar returns a term's weekly calendar of scheduled, registered, and
// conflicting meetings. Dates are a representative week, not term dates.
func (c *Client) Calendar(ctx context.Context, term string) ([]CalendarEvent, error) {
	data, _, err := c.termPage(ctx, term, "/Calendar", "/CourseBin")
	if err != nil {
		return nil, err
	}
	index := bytes.Index(data, []byte(calendarDataMarker))
	if index < 0 {
		return nil, errors.New("WebReg calendar page did not include calendar data")
	}
	var wire struct {
		Data []struct {
			ID        string    `json:"Id"`
			Title     string    `json:"Title"`
			SectionID string    `json:"SectionId"`
			Status    string    `json:"Status"`
			Start     time.Time `json:"Start"`
			End       time.Time `json:"End"`
		} `json:"Data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data[index+len(`"data":`):]))
	if err := decoder.Decode(&wire); err != nil {
		return nil, fmt.Errorf("read WebReg calendar data: %w", err)
	}
	events := make([]CalendarEvent, 0, len(wire.Data))
	for _, event := range wire.Data {
		events = append(events, CalendarEvent{
			ID: event.ID, Title: event.Title, SectionID: event.SectionID,
			Status: event.Status, Start: event.Start, End: event.End,
		})
	}
	return events, nil
}

package webreg

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"time"

	"github.com/nsigel/usc-cli/classes"
	"github.com/nsigel/usc-cli/internal/dom"
	"golang.org/x/net/html"
)

// checkoutSubmitTimeout sits past Cloudflare's 100s origin timeout so slow
// peak-registration SIS submits are not cut off while still processing.
const checkoutSubmitTimeout = 105 * time.Second

// CheckoutAction is what checkout will do with a section.
type CheckoutAction string

const (
	// CheckoutRegister registers a scheduled section the student is not yet
	// registered in.
	CheckoutRegister CheckoutAction = "register"
	// CheckoutDrop drops a registered section the student unscheduled.
	CheckoutDrop CheckoutAction = "drop"
)

var checkoutActionsByHeading = map[string]CheckoutAction{
	"You are about to REGISTER for the following sections:": CheckoutRegister,
	"You are about to DROP the following sections:":         CheckoutDrop,
}

// Checkout is a preview of the registration changes WebReg has pending for a
// term. Pass it to Submit to make exactly these changes. A preview survives a
// JSON round trip, so it can be shown, approved, and submitted later.
type Checkout struct {
	Term string `json:"term"`
	// Message is WebReg's notice above the changes, such as why nothing can
	// be submitted.
	Message string `json:"message,omitempty"`
	// Changes is empty when there is nothing to submit.
	Changes []CheckoutChange `json:"changes"`

	submitForm url.Values
}

// CheckoutChange is one section checkout will register or drop.
type CheckoutChange struct {
	Action      CheckoutAction     `json:"action"`
	CourseCode  classes.CourseCode `json:"course_code"`
	CourseTitle string             `json:"course_title"`
	Section     Section            `json:"section"`
}

// CheckoutResult is the page WebReg answers a submission with.
//
// WebReg's wording is not a dependable success signal, and it does not process
// partial registrations. To know what happened, read CourseBin afterwards and
// check each section's CourseBin.Registered.
type CheckoutResult struct {
	Term     string   `json:"term"`
	Status   string   `json:"status"`
	Messages []string `json:"messages,omitempty"`
}

// ErrCheckoutChanged means WebReg's pending changes are no longer the ones in
// the preview given to Submit. Nothing was submitted.
var ErrCheckoutChanged = errors.New("WebReg's pending changes differ from the checkout preview")

// Checkout previews the changes Submit would make. It changes nothing.
func (c *Client) Checkout(ctx context.Context, term string) (*Checkout, error) {
	_, document, err := c.termPage(ctx, term, "/Checkout", "/CourseBin")
	if err != nil {
		return nil, err
	}
	wrapper := dom.FindFirst(document, dom.Class("div", "content-wrapper-regconfirm"))
	if wrapper == nil {
		return nil, errors.New("WebReg checkout page has an unexpected layout")
	}

	checkout := &Checkout{Term: term, Changes: []CheckoutChange{}}
	if message := dom.FindFirst(wrapper, dom.Tag("h6")); message != nil {
		checkout.Message = text(message)
	}
	if checkout.Changes, err = parseCheckoutChanges(wrapper); err != nil {
		return nil, err
	}

	form := dom.FindFirst(wrapper, func(node *html.Node) bool {
		return node.Data == "form" && dom.Attr(node, "id") == "MainForm"
	})
	if form == nil {
		if len(checkout.Changes) > 0 {
			return nil, errors.New("WebReg checkout lists changes but no form to submit them")
		}
		return checkout, nil
	}
	checkout.submitForm = url.Values{}
	for name, value := range formFields(form) {
		if name != "btnSubmit" {
			checkout.submitForm.Set(name, value)
		}
	}
	if activeTerm := checkout.submitForm.Get("activeTerm"); activeTerm != "" && activeTerm != term {
		return nil, fmt.Errorf("WebReg checkout is for term %s, not %s", activeTerm, term)
	}
	return checkout, nil
}

func parseCheckoutChanges(wrapper *html.Node) ([]CheckoutChange, error) {
	var headingsAndCourses []*html.Node
	sectionRows := 0
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.ElementNode {
				switch child.Data {
				case "h5":
					if dom.HasClass(child, "RegAdDrpTitl") {
						headingsAndCourses = append(headingsAndCourses, child)
					}
				case "div":
					if dom.HasClass(child, "course-header") {
						headingsAndCourses = append(headingsAndCourses, child)
					}
					if dom.HasClass(child, "section") {
						sectionRows++
					}
				}
			}
			walk(child)
		}
	}
	walk(wrapper)

	changes := []CheckoutChange{}
	var action CheckoutAction
	for _, node := range headingsAndCourses {
		if node.Data == "h5" {
			heading := text(node)
			known := false
			if action, known = checkoutActionsByHeading[heading]; !known {
				return nil, fmt.Errorf("WebReg checkout has an unknown action heading %q", heading)
			}
			continue
		}
		if action == "" {
			return nil, errors.New("WebReg checkout lists a course before any action heading")
		}
		course, err := parseCourse(node)
		if err != nil {
			return nil, err
		}
		for _, section := range course.Sections {
			changes = append(changes, CheckoutChange{
				Action:      action,
				CourseCode:  course.Code,
				CourseTitle: course.Title,
				Section:     section,
			})
		}
	}
	if sectionRows != len(changes) {
		return nil, fmt.Errorf("WebReg checkout shows %d sections but %d could be read", sectionRows, len(changes))
	}
	return changes, nil
}

// Submit makes exactly the changes in preview: it registers and drops real
// classes and cannot be undone. It reads checkout again first and returns
// ErrCheckoutChanged, submitting nothing, if the sections to register and
// drop have changed since the preview.
//
// WebReg has no conditional submit, so a change made by another signed-in
// browser between that read and the post is not caught; use a session nothing
// else is using.
func (c *Client) Submit(ctx context.Context, preview *Checkout) (*CheckoutResult, error) {
	if preview == nil || len(preview.Changes) == 0 {
		return nil, errors.New("the checkout preview has no changes to submit")
	}
	current, err := c.Checkout(ctx, preview.Term)
	if err != nil {
		return nil, err
	}
	if !current.sameChangesAs(preview) {
		return nil, ErrCheckoutChanged
	}
	return c.postCheckout(ctx, current)
}

// SubmitWithoutRereading makes exactly the changes in preview by posting the
// form its checkout page held, without the second read Submit makes. It
// registers and drops real classes and cannot be undone. Use it only with a
// preview this client read a moment ago, when that read costs more than it
// protects: whatever was added to checkout since is submitted too.
func (c *Client) SubmitWithoutRereading(ctx context.Context, preview *Checkout) (*CheckoutResult, error) {
	if preview == nil || len(preview.Changes) == 0 {
		return nil, errors.New("the checkout preview has no changes to submit")
	}
	if preview.submitForm == nil {
		return nil, errors.New("the checkout preview has no form to submit; read it with Checkout")
	}
	if err := c.useTerm(ctx, preview.Term); err != nil {
		return nil, err
	}
	return c.postCheckout(ctx, preview)
}

func (c *Client) postCheckout(ctx context.Context, checkout *Checkout) (*CheckoutResult, error) {
	if checkout.submitForm.Get(tokenField) == "" {
		return nil, errors.New("WebReg checkout did not provide a request verification token")
	}
	if activeTerm := checkout.submitForm.Get("activeTerm"); activeTerm != "" && activeTerm != checkout.Term {
		return nil, fmt.Errorf("WebReg checkout form is for term %s, not %s", activeTerm, checkout.Term)
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, checkoutSubmitTimeout)
		defer cancel()
	}
	data, err := c.postForm(ctx, "/CheckoutResponse", checkout.submitForm, "/Checkout")
	if err != nil {
		return nil, err
	}
	return parseCheckoutResult(checkout.Term, data)
}

func (checkout *Checkout) sameChangesAs(other *Checkout) bool {
	if checkout.Term != other.Term || len(checkout.Changes) != len(other.Changes) {
		return false
	}
	left := checkout.actionsBySectionID()
	right := other.actionsBySectionID()
	return len(left) == len(checkout.Changes) && len(right) == len(other.Changes) && maps.Equal(left, right)
}

func (checkout *Checkout) actionsBySectionID() map[string]CheckoutAction {
	actions := make(map[string]CheckoutAction, len(checkout.Changes))
	for _, change := range checkout.Changes {
		actions[change.Section.ID] = change.Action
	}
	return actions
}

func parseCheckoutResult(term string, data []byte) (*CheckoutResult, error) {
	wrapper := dom.FindFirst(dom.Parse(data), dom.Class("div", "content-wrapper-regconfirm"))
	if wrapper == nil {
		return nil, errors.New("WebReg returned an unexpected checkout response; read the course bin before retrying")
	}
	result := &CheckoutResult{Term: term}
	if status := dom.FindFirst(wrapper, dom.Tag("b")); status != nil {
		result.Status = text(status)
	}
	heading := dom.FindFirst(wrapper, dom.Tag("h3"))
	var collectMessages func(*html.Node)
	collectMessages = func(node *html.Node) {
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			isStatus := child.Type == html.ElementNode && child.Data == "b" && text(child) == result.Status
			if child == heading || isStatus {
				continue
			}
			isTextBlock := child.Type == html.ElementNode &&
				strings.Contains(" div span p li ", " "+child.Data+" ") &&
				dom.FindFirst(child, dom.Tag("div")) == nil
			if isTextBlock {
				result.Messages = append(result.Messages, lines(child)...)
				continue
			}
			collectMessages(child)
		}
	}
	collectMessages(wrapper)
	return result, nil
}

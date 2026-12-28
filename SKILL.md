---
name: usc-cli
description: >
  Use the user's USC accounts through the usc CLI. Use this skill when the user
  asks what is due, about grades, announcements, or course files; whether a
  class or section has open seats; to plan or change registration; about career
  fairs and events; to look up a student; to find or book a Leavey Library room;
  to search USC Libraries, download PDFs, or submit Scan & Deliver / ILLiad
  requests; or to order food from a USC dining location.
---

# USC CLI

Run `usc` commands for the user. Pass `--help` to any command to see its flags and arguments.

## Rules

- `usc` writes JSON to stdout. All money values are integer cents.
- Errors are JSON on stderr with exit code 1. Check `code`; if `action` is `"usc auth login"`, follow the Sign in section below, and for any other `action`, run that command.
- Get the user's explicit approval for the exact action before running any mutating command: `webreg submit`, `libcal book`, `libcal cancel`, `libraries illiad submit`, `libraries illiad cancel`, `career-fair-register`, `career-fair-cancel`, `order place`, `order continue`, and `order cancel`.
- Never pick sections, rooms, times, menu modifiers, or form answers on the user's behalf. When more than one option fits, ask.
- Summarize results for the user instead of dumping raw JSON. Format money in dollars.

## Sign in

Run this flow when a command returns `"action": "usc auth login"` or `usc auth status` reports `"authenticated": false`:

1. Run `usc auth login --remote --device-name NAME` as a background command, where NAME is how the user will recognize you in their Duo devices. If the user can control a browser on this machine, use `--web` instead. The command prints a `url`, then waits until the user signs in.
2. Send the user the `url`, or open it in a browser they control. It expires in 10 minutes.
3. When the command exits, it has printed the sign-in status or an error.

Rules for sign-in:

- Never ask for or accept USC passwords, Duo codes, or session files in chat. Never read, screenshot, or type into the sign-in page.
- `--remote` end-to-end encrypts input for your machine through `usc.sh`. Do not create a tunnel or proxy. If `--remote` fails to reach `usc.sh`, report the error and stop; do not fall back to plain `usc auth login`, which prompts in a terminal.

## Courses

`usc brightspace courses` returns course IDs for `content`, `grades`, `announcements`, and `assignments`. `content --flat` returns topic IDs for `download`; `assignments` returns folder IDs for `submissions`.

`usc classes` reads the public Schedule of Classes without signing in: list `terms`, `schools`, `program` courses, `general-education` requirements and `general-education-category` courses, look up one `course`, or `search` a term.

## Registration

`usc webreg terms` lists term codes, and `courses` lists section IDs. Plan changes with `add`, `schedule`, `unschedule`, and `remove`, save `checkout` to a file, and show the preview to the user before running `submit --preview FILE --confirm`.

`submit` re-reads checkout, aborts without submitting if the pending changes differ from the preview, and otherwise registers all scheduled sections and drops any registered sections that are no longer scheduled.

## Career events

Use `usc handshake events` or `career-fairs`. `career-fair FAIR_ID` lists session IDs for `career-fair-register` and `career-fair-cancel`. Keep the same filters when paging with `--after`.

## Student directory

`usc directory students` returns student IDs for `student`.

## Library rooms

Use `usc libcal availability` for a fixed window or `schedule` for flexible times. When booking, pass the exact space ID and interval timestamps printed by `usc`.

To cancel, get the cancellation link from the user's confirmation email, list bookings with `libcal bookings LINK`, and cancel with `cancel LINK --booking ID`.

## USC Libraries

`usc libraries search QUERY` searches the public USC Libraries catalog and electronic collections without signing in (`--scope everything|catalog|articles`, `--type books|articles|journals`). `record RECORD_ID` and `resolve` (`--record`, `--doi`, `--isbn`, `--issn`, `--openurl`) return physical holdings, open-access links, Alma electronic full-text resolution URLs, and a pre-filled ILLiad URL.

`usc libraries download TARGET` downloads a PDF from a URL, DOI, or catalog record ID, routing through USC EZproxy when needed and extracting `citation_pdf_url` from publisher landing pages (`--proxy` forces EZproxy; `--raw` saves non-PDF pages).

For Scan & Deliver and Interlibrary Loan, use `usc libraries illiad status`, `requests` (`--view outstanding|delivered|all`), `request TRANSACTION_ID`, `download TRANSACTION_ID`, `submit` (`--type article|chapter|book`), and `cancel TRANSACTION_ID`. If `status` reports `"registered": false`, the user must complete one-time ILLiad New User Registration at the returned `registration_url` first.

## Dining orders

Discover choices with `usc mobileorder locations`, `payments`, `menu`, `item`, and `checkout`. Build the cart with `cart`, price it with `quote`, and show the total, payment method, and pickup time to the user before running `order place`.

## Notes

- WebReg checkout is all-or-nothing: if one section fails, nothing changes, and `messages` explains why.
- On an already-registered section, `webreg grade-option` queues a change request that takes effect at checkout.
- Some Handshake fairs require an attendee form that the user must fill out on Handshake.
- LibCal does not list existing bookings; the confirmation email is the record.
- On `libcal_booking_unknown`, the booking may have gone through. Ask the user to check their email, then run `usc libcal release`.
- An available menu item does not mean the dining location is open; check location status first.
- **Warning:** `order continue` can charge the user. Only stage `success` confirms the order is complete.
- On `mobileorder_order_unknown`, the order may have gone through. Check `orders --pending` and `orders` before retrying; never automatically retry a purchase.

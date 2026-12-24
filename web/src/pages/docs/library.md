---
layout: ../../layouts/Docs.astro
title: Go library
description: Use the usc clients from your own Go program.
---

Each command calls a Go package. The CLI only reads the flags and prints the result. You can use the same packages in your program:

```sh
go get github.com/nsigel/usc-cli
```

The import path of each package is `github.com/nsigel/usc-cli/` and the package name. The packages in `internal/` are for the `usc` command only.

| Package | Entry point |
| --- | --- |
| `brightspace` | `Open(ctx, auth.Options)` |
| `webreg` | `Open(ctx, auth.Options)` |
| `handshake` | `Open(ctx, auth.Options)` |
| `directory` | `Open(ctx, auth.Options)` |
| `libcal` | `NewPublic()` for schedules, `Open(auth.Options)` for booking |
| `mobileorder` | `Open(ctx, auth.Options)` for authenticated calls; `New().USC(ctx)` for public campus information |
| `classes` | `New()` |
| `auth` | `Options`, `Open(ctx, auth.Site, Options)` for a raw SSO session, `SessionStore`, `SiteError`, Duo device management |
| `usc` (the module root) | `SkillMD`, `CredentialsPath()`, `SessionPath()` |

## Sign in

Pass credentials directly (with `DuoTOTPSecret` or `BypassCode`), or point to the file saved by `usc auth login`:

```go
options := auth.Options{Credentials: auth.Credentials{
	Username: netID, Password: password, DuoTOTPSecret: totpSecret,
}}

// or
file, err := usc.CredentialsPath()
options := auth.Options{CredentialsFile: file}

client, err := brightspace.Open(ctx, options)
courses, err := client.Courses(ctx)
```

By default, the client keeps session cookies in memory and signs in on each run. To reuse sessions across runs, set either `SessionFile` or `SessionStore` (never both):

```go
options.SessionFile = "/var/lib/myapp/usc-session.json"

// or provide a custom SessionStore
options.SessionStore = myStore
```

- `SessionStore` implements `Load() ([]auth.StoredCookie, error)` and `Save([]auth.StoredCookie) error`. `Load` must return `auth.ErrSessionNotFound` when no session is saved.
- `auth.FileSessionStore{Path: path}` uses the same private file format as `SessionFile`, and `auth.LoadStoredCookies(path)` reads cookies from a saved session file (returning `auth.ErrSessionNotFound` when absent).
- LibCal checkout recovery derives its file path from `SessionFile`, so use `SessionFile` when you need file-backed LibCal checkout recovery.
- Do not share `usc`'s own `session.json`.
- Give each concurrent user or process its own session file or `SessionStore`.
- Call `session.Close()` when you discard a cached `*auth.Session` opened with `auth.Open` or `auth.OpenSession` to release idle HTTP connections.
- The library never prompts and never reads environment variables.

## Duo devices

The `auth` package manages Duo Mobile devices for an account through USC's Duo device management portal:

- `auth.ListDuoDevices(ctx, options)` lists enrolled phones and WebAuthn credentials.
- `auth.CreateDuoDevice(ctx, options)` enrolls and activates a new TOTP device. If `CredentialsFile` is empty, store the returned `DuoDevice.Secret` and `DuoDevice.ID` yourself.
- `auth.RenameDuoDevice(ctx, options, id, name)` renames a phone or TOTP device.
- `auth.DeleteDuoDevice(ctx, options, id)` deletes a phone or TOTP device.

## Errors

Each sign-in failure is wrapped in an `*auth.SiteError` identifying the site. Use `errors.Is` to match the cause:

| Error | Meaning |
| --- | --- |
| `auth.ErrCredentialsRequired` | No credentials and no valid session |
| `auth.ErrPasswordRejected` | USC rejected the password |
| `auth.ErrBypassRejected` | Duo rejected the bypass code |
| `auth.ErrDuoPasscodeRejected` | Duo rejected the mobile passcode |
| `auth.ErrDuoSMSRejected` | Duo rejected the SMS code |
| `auth.ErrDuoPushRejected` | The user did not approve the Duo push |
| `auth.ErrDuoPushTimedOut` | The Duo push was not approved within 90 seconds; also matches `auth.ErrDuoPushRejected` |
| `auth.ErrSessionInvalid` | The site ended the session after the client opened |

A rejected password, mobile passcode, or bypass code is only sent once; if a rejected password or bypass code came from `CredentialsFile`, the client removes it from that file.

## WebReg

`webreg` shares `classes.CourseCode`, `classes.Meeting` (with room `Location`), `classes.Instructor`, and five-digit section ID strings with `classes`.

- Use `ProgramCourses(ctx, term, prefix)` and `Course(ctx, term, code)` to read catalog pages, and `CourseBin(ctx, term)` to read `myCourseBin`.
- Preview pending registrations and drops with `Checkout(ctx, term)` and submit that preview with `Submit(ctx, preview)`. `Submit` re-reads checkout and returns `webreg.ErrCheckoutChanged` without submitting if pending changes differ from the preview. `SubmitWithoutRereading(ctx, preview)` skips the second read when you just called `Checkout` on the same client.
- Rejected WebReg requests return `*webreg.Error`, which includes `RedirectPath` (without query parameters) when WebReg redirects a request to another page such as `/Acknowledgement`.
- Call `client.Close()` when discarding a `webreg.Client` to close idle HTTP connections.

## Mobile ordering

**Warning:** `mobileorder.ContinueOrder` can charge the user.

If the result is `OutcomeUnknown`, check pending and past orders before retrying.

## Examples

```sh
go run ./examples/availability   # today's Leavey rooms, no sign-in
go run ./examples/brightspace    # your enrollments
go run ./examples/classes        # published terms and schools, no sign-in
go run ./examples/webreg         # the newest term's course bin
```

package cli

import (
	"net/url"
	"os"

	"github.com/nsigel/usc-cli/auth"
	"github.com/nsigel/usc-cli/internal/weblogin"
	"github.com/spf13/cobra"
)

// webLogin prints the sign-in page's URL, then serves the page until sign-in
// finishes, fails, or expires.
func webLogin(cmd *cobra.Command) error {
	files, err := signIn()
	if err != nil {
		return err
	}
	name, _ := cmd.Flags().GetString("device-name")
	options := weblogin.Options{
		Auth:  auth.Options{CredentialsFile: files.CredentialsFile, SessionFile: files.SessionFile, DuoDeviceName: name},
		Probe: signInProbe,
	}
	if remote, _ := cmd.Flags().GetBool("remote"); remote {
		options.Relay = "https://usc.sh"
		// A link on another site would be a phishing page, so the override
		// only reaches a relay under test on this machine.
		if site, err := url.Parse(os.Getenv("USC_RELAY_URL")); err == nil && (site.Hostname() == "localhost" || site.Hostname() == "127.0.0.1") {
			options.Relay = site.String()
		}
	}
	server, err := weblogin.Listen(options)
	if err != nil {
		return err
	}
	if err := writeJSON(cmd, server.Started()); err != nil {
		return err
	}
	if err := server.Serve(cmd.Context()); err != nil {
		return err
	}
	credentials, err := files.ResolveCredentials()
	if err != nil {
		return err
	}
	return writeJSON(cmd, authStatus{Authenticated: true, CredentialsSaved: credentials.Complete(), DuoDeviceID: credentials.DuoDeviceID})
}

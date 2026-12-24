package service

import (
	"fmt"
	"io"
	"time"

	"runfoundry/internal/adapters/localsession"
)

// DefaultURL is the web app's address when none is known.
const DefaultURL = "http://127.0.0.1:7340"

// signInURL returns a fresh sign-in link for the web app at baseURL, made
// with this OS user's local session key.
func signInURL(baseURL string) (string, error) {
	path, err := localsession.KeyPath()
	if err != nil {
		return "", err
	}
	key, err := localsession.LoadOrCreateKey(path)
	if err != nil {
		return "", err
	}
	return localsession.LoginURL(baseURL, key, time.Now()), nil
}

// printSignIn prints the sign-in line of start; it prints nothing when the
// service requires a bearer token instead.
func printSignIn(out io.Writer, baseURL string, authRequired bool) {
	if authRequired || baseURL == "" {
		return
	}
	url, err := signInURL(baseURL)
	if err != nil {
		fmt.Fprintf(out, "Sign in      unavailable (%v)\n", err)
		return
	}
	fmt.Fprintf(out, "Sign in      %s\n             (valid %s; run runfoundry open for a new link)\n", url, localsession.CodeLifetime)
}

// openSignIn prints a sign-in link for baseURL, for the open command.
func openSignIn(out, errOut io.Writer, baseURL string, authRequired bool) int {
	if authRequired {
		fmt.Fprintln(errOut, "This RunFoundry requires a bearer token (-auth-token), so there is no local sign-in link.")
		return ExitUsage
	}
	url, err := signInURL(baseURL)
	if err != nil {
		fmt.Fprintf(errOut, "could not make a sign-in link: %v\n", err)
		return ExitFailed
	}
	fmt.Fprintf(out, "Open this link in your browser to sign in (valid %s):\n\n  %s\n\n"+
		"Signing in lets this browser save model preferences and supervise runs.\n", localsession.CodeLifetime, url)
	return ExitOK
}

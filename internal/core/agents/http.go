package agents

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// drainAndClose discards the response body and closes it, ensuring the
// underlying TCP connection is returned to the HTTP client's connection pool
// for reuse. Without draining, Go's http.Transport cannot recycle the
// connection, causing a buildup of TIME_WAIT sockets during notification bursts.
func drainAndClose(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

// httpError builds an error from an HTTP response with a non-2xx status.
// It reads up to 512 bytes of the response body to include the server's error
// message (e.g. Discord rate-limit details, Pushover validation errors).
// The body is fully drained after reading so the connection can be reused.
func httpError(provider string, resp *http.Response) error {
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("%s returned %d, a redirect%s, so the message was not sent. Check the address, or the proxy in front of %s", provider, resp.StatusCode, redirectTarget(resp), provider)
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	// Drain any remaining body bytes beyond our 512-byte read.
	io.Copy(io.Discard, resp.Body)

	if len(snippet) > 0 {
		return fmt.Errorf("%s returned %d: %s", provider, resp.StatusCode, string(snippet))
	}
	return fmt.Errorf("%s returned %d", provider, resp.StatusCode)
}

// doRequest sends req and hides the address in a network error. Go puts
// the whole URL in such errors, and a notification address can hold a
// secret (the token in a Discord webhook, credentials in an Apprise
// URL), which would then show in the log and in test results.
func doRequest(client HTTPPoster, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, hideURLInError(err)
	}
	return resp, nil
}

// hideURLInError replaces the address in a *url.Error with its scheme
// and host, so the error still says which server failed. Pass it the
// error straight from client.Do or url.Parse: an error that wraps a
// *url.Error comes back as the bare *url.Error, without the wrapper's text.
func hideURLInError(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	return &url.Error{Op: ue.Op, URL: hiddenURL(ue.URL), Err: ue.Err}
}

func hiddenURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "(address hidden)"
	}
	return u.Scheme + "://" + u.Host + "/(rest hidden)"
}

// SameHostRedirectsOnly is a CheckRedirect for the notification client.
// Gotify sends its token in a header of its own, and Go copies such
// headers to whatever host a redirect points at. A redirect is followed
// only within the same server (the same host, or http to https on the
// same host name), and only when the request keeps its method and body
// (307 and 308): on 301, 302 and 303 Go would turn the POST into a GET
// without the message, which can answer 200 while nothing is sent.
// Otherwise the redirect answer is returned and reported as an error.
func SameHostRedirectsOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	first, to := via[0].URL, req.URL
	same := first.Scheme == to.Scheme && strings.EqualFold(first.Host, to.Host)
	secure := first.Scheme == "http" && to.Scheme == "https" && strings.EqualFold(first.Hostname(), to.Hostname())
	if (!same && !secure) || req.Method != via[0].Method {
		return http.ErrUseLastResponse
	}
	return nil
}

// redirectTarget names the host a redirect points at, when the answer
// gives a full address.
func redirectTarget(resp *http.Response) string {
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return " to " + u.Scheme + "://" + u.Host
}

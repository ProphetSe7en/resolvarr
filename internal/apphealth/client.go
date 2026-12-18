package apphealth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	readTimeout = 10 * time.Second
	maxBody     = 8 << 20
	maxStream   = 256 << 20 // read piece by piece, never held in memory
)

// readError is why an app could not be read. refused means it answered but
// did not accept the key; odd means it answered with something else than
// expected.
type readError struct {
	status  int // the HTTP status, when there was one
	refused bool
	odd     bool
	text    string
}

func (e *readError) Error() string { return e.text }

// client sends GET requests to one app.
type client struct {
	base string
	head string
	key  string
	http *http.Client
}

// CheckURL returns an error when raw is not an address an app can have.
func CheckURL(raw string) error {
	_, err := baseURL(raw)
	return err
}

func baseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("the address is not valid")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("the address must start with http:// or https://")
	}
	if u.Host == "" {
		return "", errors.New("the address has no host name")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address must not have anything after ? or #")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func newClient(a App) (*client, error) {
	base, err := baseURL(a.URL)
	if err != nil {
		return nil, &readError{text: err.Error()}
	}
	return &client{
		base: base,
		head: keyHeader[a.Kind],
		key:  a.Key,
		http: &http.Client{
			Timeout:       readTimeout,
			CheckRedirect: checkRedirect,
			Transport: &http.Transport{
				// #nosec G402 -- opt-in per app, for self-signed certificates on the LAN
				TLSClientConfig: &tls.Config{InsecureSkipVerify: a.TrustedCerts},
			},
		},
	}, nil
}

// checkRedirect follows a redirect within the same app: to a base URL, or
// from http to https. The key must not follow one anywhere else, and
// another port is often another app.
func checkRedirect(req *http.Request, via []*http.Request) error {
	from, to := via[len(via)-1].URL, req.URL
	same := from.Scheme == to.Scheme && strings.EqualFold(from.Host, to.Host)
	secure := from.Scheme == "http" && to.Scheme == "https" && strings.EqualFold(from.Hostname(), to.Hostname())
	if len(via) >= 5 || (!same && !secure) {
		return http.ErrUseLastResponse
	}
	return nil
}

func (c *client) get(ctx context.Context, path string, withKey bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, &readError{text: "the address is not valid"}
	}
	req.Header.Set("Accept", "application/json")
	if withKey && c.head != "" {
		req.Header.Set(c.head, c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &readError{text: transportText(err)}
	}
	return resp, nil
}

// ok asks for path and returns the answer when it is a good one.
func (c *client) ok(ctx context.Context, path string) (*http.Response, error) {
	resp, err := c.get(ctx, path, true)
	if err != nil {
		return nil, err
	}
	if err := statusError(resp); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

func statusError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &readError{status: resp.StatusCode, refused: true, text: refusedText(resp.StatusCode)}
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return &readError{odd: true, text: "the address redirects to another one, often a login page"}
	case resp.StatusCode != http.StatusOK:
		return &readError{status: resp.StatusCode, odd: true, text: fmt.Sprintf("it answered with HTTP %d", resp.StatusCode)}
	}
	return nil
}

// stream lets read go through a large answer without holding all of it.
func (c *client) stream(ctx context.Context, path string, read func(*json.Decoder) error) error {
	resp, err := c.ok(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := &io.LimitedReader{R: resp.Body, N: maxStream}
	err = read(json.NewDecoder(body))
	var syntax *json.SyntaxError
	var re *readError
	switch {
	case err == nil || errors.As(err, &re):
		return err
	case body.N <= 0:
		return &readError{odd: true, text: "the answer was too large"}
	case errors.As(err, &syntax) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return errOddAnswer()
	}
	return &readError{text: transportText(err)}
}

// json reads path into out.
func (c *client) json(ctx context.Context, path string, out any) error {
	resp, err := c.ok(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return &readError{text: transportText(err)}
	}
	if len(body) > maxBody {
		return &readError{odd: true, text: "the answer was too large"}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return errOddAnswer()
	}
	return nil
}

func refusedText(status int) string {
	if status == http.StatusForbidden {
		return "the API key was refused, or has no read access"
	}
	return "the API key was refused"
}

func errOddAnswer() error {
	return &readError{odd: true, text: "the answer was not what the app should give"}
}

// answers only checks that the app is there: path must give an answer that
// looks like want, or one of the statuses in refusals. A login page or
// another app on the address is not enough. No key is sent and nobody is
// logged in, so a wrong password can never lead to a ban.
func (c *client) answers(ctx context.Context, path string, want *regexp.Regexp, refusals ...int) error {
	resp, err := c.get(ctx, path, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if slices.Contains(refusals, resp.StatusCode) {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return &readError{odd: true, text: fmt.Sprintf("it answered with HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return &readError{text: transportText(err)}
	}
	if !want.Match(body) {
		return errOddAnswer()
	}
	return nil
}

// transportText says why nothing came back, without the address: the error
// from net/http repeats the whole URL.
func transportText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "it took too long to answer"
		}
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "it took too long to answer"
	}
	return Clean(err.Error())
}

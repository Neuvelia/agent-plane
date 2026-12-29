package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

var endpointName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// Endpoint is one configured chat completion server (F1.6b FR 8). It formats
// and marshals as its name alone. The URL is held like a secret value, so that
// no verb shows it either when an Endpoint sits in an unexported field, where
// fmt calls no method.
type Endpoint struct {
	name string
	base secrets.Value
}

// NewEndpoint accepts an http or https base URL with a host and without user
// info, query or fragment. Its errors never quote the name or the URL.
func NewEndpoint(name, rawURL string) (Endpoint, error) {
	if !endpointName.MatchString(name) {
		return Endpoint{}, errors.New("endpoint name must be 1-64 letters, digits, '_' or '-'")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		// url.Parse quotes its input, so its error is dropped.
		return Endpoint{}, errors.New("endpoint URL cannot be parsed")
	}
	if reason := checkURL(rawURL, parsed); reason != "" {
		return Endpoint{}, errors.New("endpoint URL " + reason)
	}
	return Endpoint{name: name, base: secrets.NewValue(rawURL)}, nil
}

func checkURL(raw string, u *url.URL) string {
	switch {
	case strings.IndexFunc(raw, unicode.IsSpace) >= 0:
		return "must not contain spaces"
	case u.Scheme != "http" && u.Scheme != "https":
		return "must use http or https"
	case u.Opaque != "" || u.Hostname() == "":
		return "needs a host"
	case !validPort(u):
		return "has an invalid port"
	}
	return checkExtras(raw, u)
}

// checkExtras refuses the parts of a URL that can carry a credential or change
// the request.
func checkExtras(raw string, u *url.URL) string {
	switch {
	case u.User != nil:
		return "must not contain user info"
	case u.RawQuery != "" || u.ForceQuery:
		return "must not contain a query"
	case strings.Contains(raw, "#"):
		return "must not contain a fragment"
	}
	return ""
}

func validPort(u *url.URL) bool {
	port := u.Port()
	if port == "" {
		return !strings.HasSuffix(u.Host, ":")
	}
	number, err := strconv.Atoi(port)
	return err == nil && number > 0 && number <= 65535
}

// Name returns the configured name, the only part a graph or a trace may hold.
func (e Endpoint) Name() string { return e.name }

// Format implements fmt.Formatter so that no verb prints the URL.
func (e Endpoint) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte("Endpoint(" + e.name + ")")) }

// MarshalJSON writes the name alone.
func (e Endpoint) MarshalJSON() ([]byte, error) { return json.Marshal(e.name) }

func (e Endpoint) isZero() bool { return e.base.Reveal() == "" }

// url parses the base URL again; NewEndpoint accepted it, so it cannot fail for
// an endpoint it returned.
func (e Endpoint) url() *url.URL {
	parsed, err := url.Parse(e.base.Reveal())
	if err != nil {
		return &url.URL{}
	}
	return parsed
}

func (e Endpoint) completionsURL() string { return e.url().JoinPath("chat", "completions").String() }

func (e Endpoint) port() string {
	u := e.url()
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "https":
		return "443"
	}
	return "80"
}

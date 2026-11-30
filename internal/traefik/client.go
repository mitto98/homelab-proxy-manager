package traefik

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout bounds one request to Traefik's API. The API is on loopback
// and answers in milliseconds (docs/research/traefik-api-status.md, section 6),
// so a slow answer means Traefik is stuck and the Panel should not wait for it.
const DefaultTimeout = 3 * time.Second

// pageSize is always sent. Traefik pages its listings at 100 entries by
// default and silently drops the rest, which would make hosts look missing.
const pageSize = 1000

// maxPages stops the pagination loop if a server never ends the listing.
const maxPages = 1000

// maxBody caps what one response may be read as.
const maxBody = 64 << 20

// Client reads Traefik's loopback API. It only reads; the Panel never changes
// Traefik through the API. Create it with [NewClient]; it is safe for
// concurrent use.
type Client struct {
	base string
	hc   *http.Client
}

// ClientOption customises a Client.
type ClientOption func(*Client)

// WithHTTPClient replaces the HTTP client, for tests. The client's own Timeout
// then applies instead of [DefaultTimeout].
func WithHTTPClient(hc *http.Client) ClientOption { return func(c *Client) { c.hc = hc } }

// NewClient returns a client for the API at baseURL, for example
// "http://127.0.0.1:8899".
func NewClient(baseURL string, opts ...ClientOption) *Client {
	c := &Client{base: strings.TrimRight(baseURL, "/"), hc: &http.Client{Timeout: DefaultTimeout}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// LoopbackURL is the base URL of Traefik's API on the given port.
func LoopbackURL(port int) string {
	return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// UnreachableError means Traefik's API could not be reached: connection
// refused, a timeout, or a cancelled context. It is the one error the status
// model turns into "unknown" instead of a failure.
type UnreachableError struct {
	URL string
	Err error
}

func (e *UnreachableError) Error() string {
	return "traefik API unreachable (" + e.URL + "): " + e.Err.Error()
}
func (e *UnreachableError) Unwrap() error { return e.Err }

// StatusError means the API answered with a status other than 200.
type StatusError struct {
	URL  string
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("traefik API %s: status %d: %s", e.URL, e.Code, e.Body)
}

// DecodeError means the API answered 200 with a body that is not what the
// client expects.
type DecodeError struct {
	URL string
	Err error
}

func (e *DecodeError) Error() string { return "traefik API " + e.URL + ": decode: " + e.Err.Error() }
func (e *DecodeError) Unwrap() error { return e.Err }

// IsUnreachable reports whether err means Traefik's API could not be reached.
func IsUnreachable(err error) bool {
	var u *UnreachableError
	return errors.As(err, &u)
}

// Router is the part of an /api/http/routers entry the Panel uses.
type Router struct {
	// Name includes the provider: a router "host-1-http" from the file provider
	// is "host-1-http@file".
	Name     string `json:"name"`
	Provider string `json:"provider"`
	// Status is "enabled", "disabled" (an error: Traefik did not install the
	// router) or "warning" (works, but not as configured).
	Status string `json:"status"`
	// Errors holds Traefik's own messages, null when there are none.
	Errors  []string `json:"error"`
	Rule    string   `json:"rule"`
	Service string   `json:"service"`
	Using   []string `json:"using"`
	TLS     *struct {
		CertResolver string `json:"certResolver"`
	} `json:"tls"`
}

// Service is the part of an /api/http/services entry the Panel uses.
type Service struct {
	Name         string            `json:"name"`
	Provider     string            `json:"provider"`
	Status       string            `json:"status"`
	Errors       []string          `json:"error"`
	ServerStatus map[string]string `json:"serverStatus"`
	UsedBy       []string          `json:"usedBy"`
}

// Middleware is the part of an /api/http/middlewares entry the Panel uses.
type Middleware struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Type     string   `json:"type"`
	Status   string   `json:"status"`
	Errors   []string `json:"error"`
	UsedBy   []string `json:"usedBy"`
}

// Certificate is an entry of /api/certificates: a certificate Traefik has
// actually loaded. A resolver's certificate that was never issued is absent.
type Certificate struct {
	Name     string    `json:"name"`
	SANs     []string  `json:"sans"`
	NotAfter time.Time `json:"notAfter"`
	// Status is "enabled", "warning" (under 30 days left) or "disabled" (expired).
	Status string `json:"status"`
}

// Overview is /api/overview.
type Overview struct {
	HTTP struct {
		Routers Count `json:"routers"`
	} `json:"http"`
	Certificates Count    `json:"certificates"`
	Providers    []string `json:"providers"`
}

// Count is one total of /api/overview.
type Count struct {
	Total    int `json:"total"`
	Warnings int `json:"warnings"`
	Errors   int `json:"errors"`
}

// Entrypoint is an entry of /api/entrypoints.
type Entrypoint struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Version returns Traefik's version without a leading "v", for example
// "3.7.19". It is the cheapest call and doubles as the readiness check.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"Version"`
	}
	if _, err := c.get(ctx, "/api/version", &v); err != nil {
		return "", err
	}
	return strings.TrimPrefix(v.Version, "v"), nil
}

// Overview returns /api/overview.
func (c *Client) Overview(ctx context.Context) (Overview, error) {
	var o Overview
	_, err := c.get(ctx, "/api/overview", &o)
	return o, err
}

// Routers returns every HTTP router, including Traefik's own "@internal" ones.
func (c *Client) Routers(ctx context.Context) ([]Router, error) {
	return listAll[Router](ctx, c, "/api/http/routers")
}

// Services returns every HTTP service.
func (c *Client) Services(ctx context.Context) ([]Service, error) {
	return listAll[Service](ctx, c, "/api/http/services")
}

// Middlewares returns every HTTP middleware.
func (c *Client) Middlewares(ctx context.Context) ([]Middleware, error) {
	return listAll[Middleware](ctx, c, "/api/http/middlewares")
}

// Entrypoints returns the entry points.
func (c *Client) Entrypoints(ctx context.Context) ([]Entrypoint, error) {
	return listAll[Entrypoint](ctx, c, "/api/entrypoints")
}

// Certificates returns the certificates Traefik has loaded.
func (c *Client) Certificates(ctx context.Context) ([]Certificate, error) {
	return listAll[Certificate](ctx, c, "/api/certificates")
}

// listAll reads a paged listing. It always asks for pageSize entries and still
// follows X-Next-Page, in case Traefik caps the page below pageSize.
func listAll[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	var all []T
	page := 1
	for range maxPages {
		var batch []T
		hdr, err := c.get(ctx, path+"?per_page="+strconv.Itoa(pageSize)+"&page="+strconv.Itoa(page), &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		next, ok := nextPage(hdr.Get("X-Next-Page"), page)
		if !ok {
			return all, nil
		}
		page = next
	}
	return nil, fmt.Errorf("traefik API %s: listing did not end after %d pages", path, maxPages)
}

// nextPage decodes X-Next-Page. Traefik sends "1" on the last page (the value
// wraps to the first page), and a page past the end is a 400, so only a number
// beyond the current page means there is more.
func nextPage(header string, current int) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || n <= current {
		return 0, false
	}
	return n, true
}

// get fetches path, decodes the JSON body into out and returns the headers.
func (c *Client) get(ctx context.Context, path string, out any) (http.Header, error) {
	u := c.base + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		// The URL in a *url.Error repeats u; keep the cause only.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &UnreachableError{URL: u, Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		// A body cut off or timed out mid-transfer: the API is not answering properly.
		return nil, &UnreachableError{URL: u, Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{URL: u, Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return nil, &DecodeError{URL: u, Err: err}
	}
	return resp.Header, nil
}

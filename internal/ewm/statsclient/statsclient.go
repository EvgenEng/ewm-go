// Package statsclient is the main service's window into stats-service: it
// records visits to public pages and reads back how many different visitors
// each event has had.
package statsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// App is the name under which the main service reports its visits.
const App = "ewm-main-service"

// statsEpoch is the start of the period for view counts: earlier than any visit.
var statsEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Client talks to stats-service over HTTP.
type Client struct {
	base string
	http *http.Client
	now  func() time.Time
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient replaces the HTTP client, e.g. to change the timeout.
func WithHTTPClient(c *http.Client) Option {
	return func(cl *Client) { cl.http = c }
}

// WithClock replaces the source of the current time.
func WithClock(now func() time.Time) Option {
	return func(cl *Client) { cl.now = now }
}

// New returns a Client for the stats-service at baseURL.
func New(baseURL string, opts ...Option) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("stats-service URL %q must look like http://host:port", baseURL)
	}
	c := &Client{
		base: strings.TrimRight(baseURL, "/"),
		http: newHTTPClient(),
		now:  time.Now,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// idleConns is how many idle connections to stats-service the client keeps.
// Every request of the main service to a public page makes one call, so under
// load there are as many calls at once as there are requests. The standard
// transport keeps two idle connections per host and opens a new one for
// nearly every call, and a connection that is opened and closed for each call
// cost about a tenth of the processor time of the main service under load.
const idleConns = 128

func newHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = idleConns
	transport.MaxIdleConnsPerHost = idleConns
	return &http.Client{Transport: transport, Timeout: 3 * time.Second}
}

// RecordHit tells stats-service that visitor ip has requested uri.
func (c *Client) RecordHit(ctx context.Context, uri, ip string) error {
	body, err := json.Marshal(map[string]string{
		"app":       App,
		"uri":       uri,
		"ip":        ip,
		"timestamp": httpx.FormatTime(c.now()),
	})
	if err != nil {
		return fmt.Errorf("encode hit: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/hit", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build hit request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	passRequestID(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("send hit: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return unexpected("hit", resp)
	}
	return nil
}

// Views returns the number of different visitors of each event's page. An
// event nobody has visited is absent from the result.
func (c *Client) Views(ctx context.Context, ids []int64) (map[int64]int64, error) {
	if len(ids) == 0 {
		return map[int64]int64{}, nil
	}
	q := url.Values{
		"start":  {httpx.FormatTime(statsEpoch)},
		"end":    {httpx.FormatTime(c.now().Add(time.Minute))},
		"unique": {"true"},
	}
	for _, id := range ids {
		q.Add("uris", EventURI(id))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/stats?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("build stats request: %w", err)
	}
	passRequestID(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query stats: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, unexpected("stats", resp)
	}
	var rows []struct {
		URI  string `json:"uri"`
		Hits int64  `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, fmt.Errorf("decode stats: %w", err)
	}

	views := make(map[int64]int64, len(rows))
	for _, row := range rows {
		id, ok := eventID(row.URI)
		if !ok {
			continue
		}
		views[id] += row.Hits // the same event under several apps adds up
	}
	return views, nil
}

// passRequestID hands the id of the request being served on to stats-service,
// so that both services log the same id for one user request.
func passRequestID(req *http.Request) {
	if id := httpx.RequestIDFrom(req.Context()); id != "" {
		req.Header.Set(httpx.RequestIDHeader, id)
	}
}

// EventURI is the public address of an event, as it appears in statistics.
func EventURI(id int64) string {
	return "/events/" + strconv.FormatInt(id, 10)
}

func eventID(uri string) (int64, bool) {
	rest, ok := strings.CutPrefix(uri, "/events/")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil
}

func unexpected(what string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return errors.New(what + ": stats-service answered " + resp.Status + ": " + strings.TrimSpace(string(snippet)))
}

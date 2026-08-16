package upstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var ErrUnavailable = errors.New("upstream unavailable")

type FetchParams struct {
	Num                  int
	Country, State, City string
}
type Client struct {
	BaseURL, Key string
	HTTP         *http.Client
	Timeout      time.Duration
	Retry        int
}

func New(base, key string, timeoutMS, retry int) *Client {
	tr := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 50,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	return &Client{
		BaseURL: base, Key: key, HTTP: &http.Client{Transport: tr},
		Timeout: time.Duration(timeoutMS) * time.Millisecond, Retry: retry,
	}
}
func (c *Client) Fetch(ctx context.Context, p FetchParams) ([]Proxy, error) {
	for attempt := 0; attempt <= c.Retry; attempt++ {
		raw, retry, e := c.fetchRaw(ctx, p)
		if e == nil {
			proxies := Parse(raw)
			if len(proxies) == 0 {
				return nil, ErrUnavailable
			}
			return proxies, nil
		}
		if !retry || attempt == c.Retry {
			return nil, ErrUnavailable
		}
		select {
		case <-ctx.Done():
			return nil, ErrUnavailable
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil, ErrUnavailable
}
func (c *Client) fetchRaw(ctx context.Context, p FetchParams) (string, bool, error) {
	u, e := url.Parse(c.BaseURL)
	if e != nil {
		return "", false, e
	}
	q := u.Query()
	q.Set("key", c.Key)
	q.Set("port", "443")
	q.Set("num", strconv.Itoa(p.Num))
	q.Set("country", p.Country)
	q.Set("state", p.State)
	q.Set("city", p.City)
	q.Set("type", "2")
	q.Set("format", "n")
	u.RawQuery = q.Encode()
	reqCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, e := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if e != nil {
		return "", false, e
	}
	resp, e := c.HTTP.Do(req)
	if e != nil {
		return "", true, e
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return "", true, fmt.Errorf("status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false, ErrUnavailable
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if e != nil {
		return "", true, e
	}
	return string(b), false, nil
}

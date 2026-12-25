package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client wraps HTTP calls to the GeoPulse REST API.
type Client struct {
	base   string // e.g. "http://localhost:8080"
	client *http.Client
}

// NewClient creates a Client pointing at the given base URL.
func NewClient(baseURL string) *Client {
	return &Client{
		base: strings.TrimRight(baseURL, "/"),
		client: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) getContext(ctx context.Context, path string, query url.Values, dst any) error {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("invalid GeoPulse API URL")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("http get %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s. Data unavailable, do not report zero matches", resp.StatusCode, path)
	}
	if view := query.Get("view"); view != "" && resp.Header.Get("X-Market-View") != view {
		return fmt.Errorf("GeoPulse did not confirm market view %q", view)
	}
	// Places includes raw reviews and photos even for category searches.
	const maxBody = 32 << 20
	body := &io.LimitedReader{R: resp.Body, N: maxBody + 1}
	dec := json.NewDecoder(body)
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid response from %s: %w", path, err)
	}
	if dec.Decode(new(any)) != io.EOF || body.N == 0 {
		return fmt.Errorf("unexpected or oversized response from %s", path)
	}
	return nil
}

// GetSaturation calls GET /api/saturation.
func (c *Client) GetSaturation(ctx context.Context, lat, lng, radius float64, category string) (json.RawMessage, error) {
	q := url.Values{
		"lat":    {fmt.Sprintf("%f", lat)},
		"lng":    {fmt.Sprintf("%f", lng)},
		"radius": {fmt.Sprintf("%f", radius)},
	}
	if category != "" {
		q.Set("category", category)
	}
	var result json.RawMessage
	err := c.getContext(ctx, "/api/saturation", q, &result)
	return result, err
}

// GetHeatmap calls GET /api/heatmap.
func (c *Client) GetHeatmap(ctx context.Context, minLat, minLng, maxLat, maxLng, cellSize float64, category string) (json.RawMessage, error) {
	q := url.Values{
		"min_lat":   {fmt.Sprintf("%f", minLat)},
		"min_lng":   {fmt.Sprintf("%f", minLng)},
		"max_lat":   {fmt.Sprintf("%f", maxLat)},
		"max_lng":   {fmt.Sprintf("%f", maxLng)},
		"cell_size": {fmt.Sprintf("%f", cellSize)},
	}
	if category != "" {
		q.Set("category", category)
	}
	var result json.RawMessage
	err := c.getContext(ctx, "/api/heatmap", q, &result)
	return result, err
}

// GetLocationContext calls GET /api/sofiaplan/context.
func (c *Client) GetLocationContext(ctx context.Context, lat, lng float64) (json.RawMessage, error) {
	q := url.Values{
		"lat": {fmt.Sprintf("%f", lat)},
		"lng": {fmt.Sprintf("%f", lng)},
	}
	var result json.RawMessage
	err := c.getContext(ctx, "/api/sofiaplan/context", q, &result)
	return result, err
}

// ListRetailListings calls GET /api/retail-listings.
func (c *Client) ListRetailListings(ctx context.Context) (json.RawMessage, error) {
	var result json.RawMessage
	err := c.getContext(ctx, "/api/retail-listings", nil, &result)
	return result, err
}

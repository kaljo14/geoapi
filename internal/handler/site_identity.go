package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

const siteIssuer = "https://clerk.lonctus.com"

var errSiteSession = errors.New("invalid session")

type siteClaims struct {
	jwt.RegisteredClaims
	Session string `json:"sid"`
	Party   string `json:"azp"`
	Status  string `json:"sts"`
}

// Recheck the forwarded session at the private data boundary. Identity never
// comes from the body, query, proxy headers or an unverified JWT payload.
func siteOwner(token string, keys jwt.Keyfunc) (string, error) {
	var c siteClaims
	parsed, err := jwt.ParseWithClaims(token, &c, keys,
		jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(siteIssuer),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(5*time.Second))
	if err != nil || !parsed.Valid || c.Subject == "" || len(c.Subject) > 160 || c.Session == "" || c.Status == "pending" ||
		(c.Party != "https://lonctus.com" && c.Party != "https://www.lonctus.com") {
		return "", errSiteSession
	}
	return c.Subject, nil
}

// Fetch public keys only when a user opens the site workspace. Bound both
// request duration and retries during an outage. Never follow a token URL.
type siteKeys struct {
	mu    sync.Mutex
	until time.Time
	keys  keyfunc.Keyfunc
}

func (s *siteKeys) get(ctx context.Context) (keyfunc.Keyfunc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.until) {
		if s.keys == nil {
			return nil, errors.New("key service unavailable")
		}
		return s.keys, nil
	}
	s.keys = nil
	s.until = time.Now().Add(10 * time.Second)
	client := http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, siteIssuer+"/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("key service unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, err
	}
	keys, err := keyfunc.NewJWKSetJSON(data)
	if err != nil {
		return nil, err
	}
	s.keys = keys
	s.until = time.Now().Add(5 * time.Minute)
	return keys, nil
}
func (s *siteKeys) session(r *http.Request) (string, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(token) > 16384 {
		return "", errSiteSession
	}
	keys, err := s.get(r.Context())
	if err != nil {
		return "", err
	}
	return siteOwner(token, keys.KeyfuncCtx(r.Context()))
}

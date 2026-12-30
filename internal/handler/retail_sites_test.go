package handler

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestSiteIdentity(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks := fmt.Sprintf(`{"keys":[{"kty":"RSA","kid":"test","use":"sig","alg":"RS256","n":"%s","e":"AQAB"}]}`,
		base64.RawURLEncoding.EncodeToString(key.N.Bytes()))
	set, err := keyfunc.NewJWKSetJSON([]byte(jwks))
	require.NoError(t, err)
	keys := &siteKeys{keys: set, until: time.Now().Add(time.Minute)}
	req := httptest.NewRequest(http.MethodGet, "/api/retail-sites?account=someone", nil)
	req.Header.Set("X-User-Id", "someone")
	_, err = keys.session(req)
	require.ErrorIs(t, err, errSiteSession)
	claims := siteClaims{Session: "session", Party: "https://lonctus.com", RegisteredClaims: jwt.RegisteredClaims{
		Issuer: siteIssuer, Subject: "owner", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}}
	sign := func(c siteClaims, k *rsa.PrivateKey) {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
		tok.Header["kid"] = "test"
		encoded, e := tok.SignedString(k)
		require.NoError(t, e)
		req.Header.Set("Authorization", "Bearer "+encoded)
	}
	sign(claims, key)
	owner, err := keys.session(req)
	require.NoError(t, err)
	require.Equal(t, "owner", owner)
	for _, alter := range []func(*siteClaims){
		func(c *siteClaims) { c.Subject = "" },
		func(c *siteClaims) { c.Session = "" },
		func(c *siteClaims) { c.Status = "pending" },
		func(c *siteClaims) { c.Party = "https://elsewhere.invalid" },
		func(c *siteClaims) { c.Issuer = "https://elsewhere.invalid" },
		func(c *siteClaims) { c.ExpiresAt = nil },
		func(c *siteClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute)) },
	} {
		c := claims
		alter(&c)
		sign(c, key)
		_, err = keys.session(req)
		require.ErrorIs(t, err, errSiteSession)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	sign(claims, other)
	rec := httptest.NewRecorder()
	privateSites(nil, keys.session)(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
}

const testSiteID = "7f55de11-61db-45f4-9f8c-f38846a3aa76"
const candidateFields = `"evidence":"candidate","reviewer":"","source":"","date":""`
const validSiteDocument = `{
 "schema":1,"name":"Shop","district":"","stage":"lead","format":"","requirements":"",
 "nextAction":"","due":"","notes":"private","decision":"",
 "decisions":[{"stage":"lead","reason":"initial","changedAt":"2025-01-02T00:00:00Z"}],
 "location":{"address":"","building":"","unit":"","entrance":"",` + candidateFields + `},
 "sources":[],"history":[],"corrections":[],"visits":[],
 "costs":{"rent":"650,25","extras":"","estimate":"42.50","upfront":"0","vat":"unknown"},
 "checks":{
  "Frontage":{"required":true,"status":"pass"},"Depth":{"required":false,"status":"unknown"},
  "Floor":{"required":false,"status":"unknown"},"Access":{"required":false,"status":"unknown"},
  "Deliveries":{"required":false,"status":"unknown"},"Parking":{"required":false,"status":"unknown"},
  "Permitted use evidence":{"required":false,"status":"unknown"},"Ventilation":{"required":false,"status":"unknown"},
  "Utilities":{"required":false,"status":"unknown"},"Lease constraints":{"required":true,"status":"fail"}
 }
}`

func testSiteChange(old, replacement string) siteEdit {
	return siteEdit{ID: testSiteID, Data: json.RawMessage(strings.Replace(validSiteDocument, old, replacement, 1))}
}

func TestSiteInput(t *testing.T) {
	confirm := `"evidence":"visit","point":{"lat":42.69,"lng":23.32},"date":"2025-01-02","source":"Field visit","reviewer":"Operator"`
	require.True(t, testSiteChange(candidateFields, confirm).valid())
	require.True(t, testSiteChange(candidateFields, candidateFields).valid())
	for _, loc := range []string{
		`"evidence":"visit"`, `"evidence":"building"`, candidateFields + `,"point":{"lat":44,"lng":24}`,
		strings.Replace(confirm, "Operator", "", 1), strings.Replace(confirm, "Field visit", "", 1), strings.Replace(confirm, "2025-01-02", "yesterday", 1),
	} {
		require.False(t, testSiteChange(candidateFields, loc).valid())
	}
	source := `{"kind":"rent","label":"Offer","key":"imot:123","observedAt":"","status":"","savedPin":true,
	 "original":{"lat":42.67,"lng":23.36},"asking":{"price_eur":655,"price_usd":null,"price_from":false,"vat":"unknown"}}`
	require.True(t, testSiteChange(`"sources":[]`, `"sources":[`+source+`]`).valid())
	require.False(t, testSiteChange(`"history":[]`, `"history":[`+strings.Replace(source, "42.67", `"missing"`, 1)+`]`).valid())
	require.False(t, testSiteChange(`"sources":[]`, `"sources":[`+strings.Replace(source, `"unknown"`, "{}", 1)+`]`).valid())
	for _, tc := range [][2]string{
		{`"stage":"lead"`, `"stage":"future"`},
		{`"reason":"initial"`, `"reason":42`},
		{`"changedAt":"2025-01-02T00:00:00Z"`, `"changedAt":"unknown"`},
		{`"name":"Shop"`, `"Name":"Shop"`},
		{"Shop", strings.Repeat("😀", 61)},
		{`"visits":[]`, `"visits":[{"date":"2025-01-02","note":" " }]`},
		{`"sources":[]`, `"sources":[{"key":false}]`},
		{`"history":[]`, `"history":null`},
		{`"corrections":[]`, `"corrections":[{"prior":{},"changedAt":"2025-01-02T00:00:00Z"}]`},
		{`"checks"`, `"other"`}, {"Frontage", "Sign"}, {"pass", "invalid"},
		{`"required":true`, `"required":"yes"`},
		{`"costs"`, `"other"`}, {`"extras":""`, `"extras":null`},
		{"650,25", "650.123"}, {"42.50", "-1"}, {"650,25", "1000000000"},
	} {
		require.False(t, testSiteChange(tc[0], tc[1]).valid(), tc)
	}
}

func TestSiteCalendar(t *testing.T) {
	for _, tc := range []struct {
		utc, day string
		valid    bool
	}{
		{"2026-01-01T21:59:59Z", "2026-01-02", false},
		{"2026-01-01T22:00:00Z", "2026-01-02", true},
		{"2026-07-01T20:59:59Z", "2026-07-02", false},
		{"2026-07-01T21:00:00Z", "2026-07-02", true},
		{"2026-07-01T21:00:00Z", "2026-02-29", false},
	} {
		now, err := time.Parse(time.RFC3339, tc.utc)
		require.NoError(t, err)
		confirmed := `"evidence":"contact","point":{"lat":42.69,"lng":23.32},"date":"` + tc.day + `","source":"Call","reviewer":"Operator"`
		visit := `"visits":[{"date":"` + tc.day + `","note":"Reviewed frontage"}]`
		require.Equal(t, tc.valid, testSiteChange(candidateFields, confirmed).validAt(now), tc)
		require.Equal(t, tc.valid, testSiteChange(`"visits":[]`, visit).validAt(now), tc)
	}
}

func TestPrivateSites(t *testing.T) {
	url := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for PostgreSQL tests")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	ddl, err := os.ReadFile("../../migrations/000064_retail_sites.up.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, strings.Replace(string(ddl), "CREATE TABLE", "CREATE TEMP TABLE", 1))
	require.NoError(t, err)
	call := func(want int, owner string, body string) string {
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		r := httptest.NewRequest(method, "/api/retail-sites?owner=a", strings.NewReader(body))
		w := httptest.NewRecorder()
		privateSites(pool, func(*http.Request) (string, error) { return owner, nil })(w, r)
		require.Equal(t, want, w.Code, w.Body.String())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		return w.Body.String()
	}
	payload := func(account string, rev int) string {
		return fmt.Sprintf(`{"id":%q,"account":%q,"revision":%d,"data":%s}`, testSiteID, account, rev, validSiteDocument)
	}
	call(http.StatusUnauthorized, "", "")
	call(http.StatusBadRequest, "a", payload("a", 0)+"{}")
	call(http.StatusBadRequest, "a", strings.Replace(payload("a", 0), "Shop", strings.Repeat("x", 70000), 1))
	call(http.StatusBadRequest, "a", strings.Replace(payload("a", 0), `"checks"`, `"missing"`, 1))
	call(http.StatusForbidden, "b", payload("a", 0))
	require.Contains(t, call(http.StatusOK, "a", payload("a", 0)), `"revision":1`)
	call(http.StatusConflict, "a", payload("a", 0))
	call(http.StatusConflict, "b", payload("b", 1))
	require.JSONEq(t, `{"account":"b","result":[]}`, call(http.StatusOK, "b", ""))
	require.Contains(t, call(http.StatusOK, "a", strings.Replace(payload("a", 1), "private", "visited", 1)), `"revision":2`)
	call(http.StatusConflict, "a", payload("a", 1))
	call(http.StatusOK, "b", payload("b", 0))
	require.Contains(t, call(http.StatusOK, "a", ""), "visited")
	require.NotContains(t, call(http.StatusOK, "b", ""), "visited")
	// Upgrade an existing record, verify a read after the JSONB round trip,
	// and keep both the observation and the assumptions private.
	extra := strings.ReplaceAll(selectionExample, "2026-", "2016-")
	extended := strings.Replace(payload("a", 2), `"schema":1`, `"schema":1,`+extra, 1)
	call(http.StatusBadRequest, "a", strings.Replace(extended, `"minutes":15`, `"minutes":0`, 1))
	require.Contains(t, call(http.StatusOK, "a", extended), `"revision":3`)
	read := call(http.StatusOK, "a", "")
	for _, field := range []string{"coffee", "87,50", "Street works", "07:25"} {
		require.Contains(t, read, field)
		require.NotContains(t, call(http.StatusOK, "b", ""), field)
	}
	_, err = pool.Exec(ctx, `INSERT INTO retail_sites (owner_id,site_id,revision,document) SELECT 'full',gen_random_uuid(),1,'{}'::jsonb FROM generate_series(1,200)`)
	require.NoError(t, err)
	call(http.StatusUnprocessableEntity, "full", payload("full", 0))
}

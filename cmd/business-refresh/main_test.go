package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/neofyis/geopulse/migrations"
	"github.com/stretchr/testify/require"
)

const (
	columns  = "\ufeffplace_id,op,category,name,old_seen,seen,issuer,source,reference,evidence,metres,corroboration\r\n"
	one      = "ChIJ_A,refresh,gym,Спорт,2025-01-02 03:04:05.123456,2025-12-24 10:11:12,MultiSport BG,https://locations.mymultisport.bg/locations,branch-1,Reviewed address,12.5,\r\n"
	two      = "atp:operator:2,refresh,grocery store,Shop,2025-01-02 03:04:05.123456,2025-12-24 10:11:12.123,AllThePlaces,https://mini-mart.bg/,operator:2,Reviewed branch,,second-source\r\n"
	addition = "atp:operator:3,insert,grocery store,Store,,2025-12-24 10:11:12,AllThePlaces,https://mini-mart.bg/,operator:3,New branch,100,other-source\r\n"
)

func parse(text string) (batch, error) {
	return readBatch(strings.NewReader(text), time.Date(2025, 12, 25, 0, 0, 0, 0, time.UTC))
}

func TestEvidence(t *testing.T) {
	b, err := parse(columns + one + two + addition)
	require.NoError(t, err)
	require.Len(t, b.rows, 2)
	require.Equal(t, 1, b.excluded)
	require.Equal(t, 123456000, b.rows[0].old.Nanosecond())
	require.Equal(t, 12.5, *b.rows[0].metres)
	require.Nil(t, b.rows[1].metres)
	for _, bad := range []string{"", addition, one + strings.ReplaceAll(one, "branch-1", "branch-2"), one + strings.ReplaceAll(one, "ChIJ_A", "ChIJ_B"), strings.Replace(two, "atp:operator:2", "atp:operator:4", 1), "incomplete\n"} {
		_, err := parse(columns + bad)
		require.Error(t, err)
	}
	for old, bad := range map[string]string{
		"refresh": "delete", "ChIJ_A": "manual", "2025-12": "2026-01", "2025-01": "2025-13",
		"2025-12-24": "2024-12-24", "123456": "1234567", "https": "http", "MultiSport BG": "Other issuer",
		"gym": "carwash", "locations.mymultisport.bg": "locations.mymultisport.bg.example.com",
		"https://": "https://user@", "branch-1": "", "Reviewed address": " ", "12.5": "NaN",
	} {
		_, err := parse(columns + strings.ReplaceAll(one, old, bad))
		require.Error(t, err, old)
	}
}

func TestLocalOnly(t *testing.T) {
	for _, raw := range []string{"", "postgres://example.org/db", "postgres://127.0.0.1,10.1.1.1/db"} {
		_, err := localConfig(raw)
		require.Error(t, err, raw)
	}
	_, err := localConfig("postgres://127.0.0.1/db")
	require.NoError(t, err)
}

func TestRefreshTransaction(t *testing.T) {
	raw := os.Getenv("BUSINESS_REFRESH_TEST_PORT")
	if raw == "" {
		t.Skip("set BUSINESS_REFRESH_TEST_PORT for marked disposable PostGIS")
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	require.NoError(t, err)
	cfg, err := localConfig(fmt.Sprintf("postgres://postgres@127.0.0.1:%d/business_refresh_disposable?sslmode=disable", port))
	require.NoError(t, err)
	ctx := t.Context()
	db, err := pgx.ConnectConfig(ctx, cfg)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close(ctx)) }()
	var marked bool
	require.NoError(t, db.QueryRow(ctx, `SELECT current_database()='business_refresh_disposable'
  AND shobj_description(oid,'pg_database')='business-refresh-disposable'
  FROM pg_database WHERE datname=current_database()`).Scan(&marked))
	require.True(t, marked)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, query, args...)
		require.NoError(t, err)
	}
	schema := fmt.Sprintf("refresh_%d", time.Now().UnixNano())
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec("SET search_path=" + schema + ",public")
	for _, file := range []string{"000002_places.up.sql", "000065_business_observations.up.sql"} {
		migration, err := migrations.FS.ReadFile(file)
		require.NoError(t, err)
		exec(string(migration))
	}
	b, err := parse(columns + one + two + addition)
	require.NoError(t, err)
	exec(`INSERT INTO places(place_id,name,category,business_status,rating,reviews,scraped_at) VALUES
 ('ChIJ_A','Спорт','gym','OPERATIONAL',4.2,'original',$1),
 ('atp:operator:2','Shop','grocery store','CLOSED_TEMPORARILY',3.1,'old',$1),
 ('ChIJ_C','Unseen','gym','OPERATIONAL',3.0,'other',$1)`, b.rows[0].old)
	_, err = refresh(ctx, db, b, b.sha)
	require.ErrorContains(t, err, "no matching operational")
	exec("UPDATE places SET business_status='OPERATIONAL' WHERE place_id='atp:operator:2'")
	_, err = refresh(ctx, db, b, "different")
	require.ErrorContains(t, err, "digest")
	for _, replacement := range []string{"Other shop", "Shop"} {
		exec("UPDATE places SET name=$1 WHERE place_id='atp:operator:2'", replacement)
		r, err := refresh(ctx, db, b, "")
		if replacement == "Shop" {
			require.NoError(t, err)
			require.Equal(t, 2, r.Pending)
		} else {
			require.Error(t, err)
		}
	}
	var ok bool
	require.NoError(t, db.QueryRow(ctx, `SELECT bool_and(scraped_at=$1) AND count(*)=3 AND NOT EXISTS(SELECT FROM business_observations) FROM places`, b.rows[0].old).Scan(&ok))
	require.True(t, ok)
	r, err := refresh(ctx, db, b, b.sha)
	require.NoError(t, err)
	require.Equal(t, 2, r.Applied)
	r, err = refresh(ctx, db, b, b.sha)
	require.NoError(t, err)
	require.Equal(t, 2, r.Current)
	require.Zero(t, r.Applied)
	require.NoError(t, db.QueryRow(ctx, `SELECT (SELECT count(*)=3 FROM places)
 AND (SELECT count(*)=2 AND bool_and(b.observed_at=p.scraped_at AND b.previous_at=$1 AND b.file_sha256=$2)
      FROM places p JOIN business_observations b USING(place_id))
 AND (SELECT rating=4.2 AND reviews='original' AND business_status='OPERATIONAL' FROM places WHERE place_id='ChIJ_A')
 AND (SELECT scraped_at=$1 AND business_status='OPERATIONAL' FROM places WHERE place_id='ChIJ_C')`, b.rows[0].old, b.sha).Scan(&ok))
	require.True(t, ok)
	reassigned, err := parse(columns + strings.NewReplacer("ChIJ_A", "ChIJ_C", "Спорт", "Unseen").Replace(one))
	require.NoError(t, err)
	_, err = refresh(ctx, db, reassigned, reassigned.sha)
	require.ErrorContains(t, err, "already belongs")
	stale, err := parse(columns + strings.Replace(one, "10:11:12", "10:11:14", 1))
	require.NoError(t, err)
	_, err = refresh(ctx, db, stale, stale.sha)
	require.ErrorContains(t, err, "stale")
}

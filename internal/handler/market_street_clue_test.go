package handler

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestMarketStreetClue(t *testing.T) {
	require.Contains(t, marketDetail(false), "'street_clue',"+marketStreetClue)
	require.NotContains(t, marketDetail(true), "'street_clue'")
	db := os.Getenv("RENTAL_TEST_DATABASE_URL")
	if db == "" {
		t.Skip("set RENTAL_TEST_DATABASE_URL for street clue tests")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, db)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close(ctx)) }()

	const ad = "https://www.imot.bg/obiava-2c178462619425660-dava-pod-naem-magazin-grad-sofiya-"
	const query = `SELECT ` + marketStreetClue + ` FROM (
 SELECT @source::text AS source,@id::text AS external_id,@category::text AS category,
   @url::text AS url,@state::text AS lifecycle,@missing::int AS missing_count,@location::text AS location
) p`
	read := func(url string, change pgx.NamedArgs) []byte {
		t.Helper()
		args := pgx.NamedArgs{"source": "imot", "id": "178462619425660", "category": "Shop",
			"url": url, "state": "active", "missing": 0, "location": nil}
		for k, v := range change {
			args[k] = v
		}
		var clue []byte
		require.NoError(t, conn.QueryRow(ctx, query, args).Scan(&clue))
		return clue
	}
	require.JSONEq(t, `{"kind":"bul","name":"hristo botev","source":"imot_url"}`,
		string(read(ad+"banishora-bul-hristo-botev", nil)))
	require.JSONEq(t, `{"kind":"ul","name":"beli dunav","source":"imot_url"}`,
		string(read(ad+"vrabnitsa-2-ul-beli-dunav", nil)))
	require.JSONEq(t, `{"kind":"pl","name":"garibaldi","source":"imot_url"}`,
		string(read(ad+"tsentar-pl-garibaldi", nil)))
	for _, suffix := range []string{
		"lozenets", "lozenets-ul-", "vrabnitsa-2-ul-269", "lyulin-1-bl-19", "tsentar-ul-iskar-12a",
		"tsentar-ul-iskar-bul-botev", "tsentar-ul-iskar?x=3", "tsentar-ul-iskar-bl-test",
		"tsentar-ul-iskar-12-a", "tsentar-bul-botev/nearby", "tsentar-ul-do-parka",
	} {
		require.Nil(t, read(ad+suffix, nil), suffix)
	}
	for _, change := range []pgx.NamedArgs{
		{"id": "178462619425661"}, {"source": "imot_sale"}, {"source": "imoti"},
		{"state": "withdrawn"}, {"missing": 1}, {"category": "Office"}, {"location": "reviewed"},
		{"url": "https://example.test/obiava-2c178462619425660-dava-pod-naem-magazin-grad-sofiya-banishora-ul-iskar"},
	} {
		require.Nil(t, read(ad+"banishora-ul-iskar", change), change)
	}
}

package handler

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// This endpoint exists only on the opt-in loopback Compose stack. The key
// stays outside the frontend and rotates whenever the local API starts.
func RegisterLocalReviews(r chi.Router, pool *pgxpool.Pool, log *zap.Logger) error {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(raw[:])
	// Atomically replace the local CLI key without following a pre-existing symlink.
	key, err := os.CreateTemp("/tmp", "rental-review-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(key.Name()) }()
	_, writeErr := key.WriteString(token + "\n")
	if err := errors.Join(writeErr, key.Close()); err != nil {
		return err
	}
	if err := os.Rename(key.Name(), "/tmp/rental-review.key"); err != nil {
		return err
	}
	r.Post("/api/cadastre/reviews", reviewHandler(pool, log, token))
	return nil
}

type reviewRequest struct {
	Source      string `json:"source"`
	Offer       string `json:"offer_id"`
	Version     string `json:"version"`
	Fingerprint string `json:"fingerprint"`
	Revision    int64  `json:"revision"`
	Action      string `json:"action"`
	Building    string `json:"building_id"`
	Unit        string `json:"unit_id"`
	Reason      string `json:"reason"`
}

const insertReview = `
INSERT INTO rental_reviews(source,external_id,dataset_id,observation_id,fingerprint,action,building_id,unit_id,reviewer,reason)
SELECT source,external_id,dataset_id,current_observation,fingerprint,$6,nullif($7,''),nullif($8,''),'local-reviewer',$9
FROM rental_resolutions
WHERE source=$1 AND external_id=$2 AND dataset_id=$3 AND fingerprint=$4 AND revision=$5 AND NOT land
 AND ($6 <> 'reject' OR (building_id IS NULL AND NOT ($7=ANY(rejected))))
RETURNING id`

func reviewHandler(pool *pgxpool.Pool, log *zap.Logger, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "Reviewer key required", http.StatusForbidden)
			return
		}
		var q reviewRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&q) != nil || (q.Action != "confirm" && q.Action != "reject" && q.Action != "clear") ||
			(q.Action == "clear") != (q.Building == "") || (q.Unit != "" && q.Action != "confirm") ||
			len([]rune(strings.TrimSpace(q.Reason))) < 5 || len([]rune(q.Reason)) > 800 {
			http.Error(w, "Invalid decision or evidence", http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			// Serialize reviewers against one another and the ingestion/activation writers.
			var locked int
			if err := tx.QueryRow(ctx, `SELECT 1 FROM offers o CROSS JOIN cadastre_current c
     WHERE o.source=$1 AND o.external_id=$2 AND o.lifecycle='active' AND c.dataset_id=$3
     FOR UPDATE OF o FOR SHARE OF c`, q.Source, q.Offer, q.Version).Scan(&locked); err != nil {
				return err
			}
			var id int64
			return tx.QueryRow(ctx, insertReview, q.Source, q.Offer, q.Version, q.Fingerprint, q.Revision, q.Action, q.Building, q.Unit, strings.TrimSpace(q.Reason)).Scan(&id)
		})
		var pe *pgconn.PgError
		if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && strings.HasPrefix(pe.Code, "23")) {
			http.Error(w, "Offer, review or property changed. Refresh and retry.", http.StatusConflict)
			return
		}
		if err != nil {
			log.Error("rental review", zap.Error(err))
			http.Error(w, "Could not save review", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

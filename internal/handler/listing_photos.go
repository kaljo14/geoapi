package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Keep slow portal reads out of the market query slots. Serialize reads per
// portal, including simultaneous clicks on the same listing.
type galleryEntry struct {
	body    []byte
	expires time.Time
}
type galleryReader struct {
	slot  chan struct{}
	cache map[string]galleryEntry
}

var galleries = func() map[string]*galleryReader {
	readers := map[string]*galleryReader{}
	for _, name := range []string{"address", "bgproperties", "imot", "imoti", "home2u"} {
		readers[name] = &galleryReader{make(chan struct{}, 1), make(map[string]galleryEntry)}
	}
	return readers
}()

func listingPhotos(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, sale bool) {
	args, err := marketParams(r.URL.Query(), sale)
	if err != nil {
		http.Error(w, "Invalid listing", 400)
		return
	}
	source := args["offerSource"].(string)
	portal, _, _ := strings.Cut(source, "_")
	reader := galleries[portal]
	if reader == nil {
		http.Error(w, "Unknown portal", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var url string
	var saved []byte
	var observation int64
	// Never fetch a client-supplied URL. The collector also enforces a fixed
	// HTTPS origin, robots policy, response size and no redirects.
	err = pool.QueryRow(ctx, `SELECT b.canonical_url,o.current_observation,`+galleryURLs+` FROM offers o JOIN offer_observations b
 ON b.id=o.current_observation LEFT JOIN offer_galleries g ON g.source=o.source AND g.external_id=o.external_id AND g.canonical_url=b.canonical_url WHERE o.source=$1 AND o.external_id=$2 AND o.lifecycle='active'`, source, args["offer"]).Scan(&url, &observation, &saved)
	if err != nil {
		http.Error(w, "Listing unavailable", 404)
		return
	}
	if len(saved) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "private, max-age=900")
		_, _ = w.Write(saved)
		return
	}
	select {
	case reader.slot <- struct{}{}:
		defer func() { <-reader.slot }()
	case <-ctx.Done():
		http.Error(w, "Portal busy", http.StatusServiceUnavailable)
		return
	}
	entry := reader.cache[url]
	if time.Now().After(entry.expires) {
		// The script also accepts a --batch argument in the URL position.
		// Only send stored HTTPS URLs for one-off requests.
		if !strings.HasPrefix(url, "https://") {
			http.Error(w, "Gallery unavailable", http.StatusBadGateway)
			return
		}
		cmd := exec.CommandContext(ctx, "python3", "-B", "scraper/gallery.py")
		cmd.Args = append(cmd.Args, portal, url, "--locations")
		raw, err := cmd.Output()
		body, info, parseErr := splitGallery(raw)
		if err != nil || parseErr != nil || len(raw) > 1<<20 || !json.Valid(body) {
			http.Error(w, "Gallery unavailable", http.StatusBadGateway)
			return
		}
		if os.Getenv("COLLECT_GALLERIES") == "1" {
			target := galleryTarget{source, args["offer"].(string), url, observation}
			_ = storeEvidence(ctx, pool, target, info)
			if len(body) > 3 {
				_ = storeGallery(ctx, pool, target, body)
			}
		}
		entry = galleryEntry{body, time.Now().Add(6 * time.Hour)}
		// Bound retained response bodies to 4 MiB per portal. Large galleries
		// are still served and persisted, just not held in the process cache.
		if len(body) <= 16<<10 {
			if len(reader.cache) >= 256 {
				for key := range reader.cache {
					delete(reader.cache, key)
					break
				}
			}
			reader.cache[url] = entry
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, max-age=900")
	_, _ = w.Write(entry.body)
}

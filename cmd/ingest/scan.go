package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const search = "https://address.bg/rent/sofia/l4451?estateTypes=16,6,1,13,20,28,29,26,22,19,21,25"

type portal struct{ key, search, version string }

var address = portal{"address", search, "address-v1"}
var bulgarian = portal{"bgproperties", "https://www.bulgarianproperties.com/Shops_in_the_town_of_Sofia/index.html", "bgproperties-v1"}
var home2u = portal{"home2u", "https://home2u.bg/en/shops-for-rent-in-sofia/", "home2u-v1"}
var imot = portal{"imot", "https://www.imot.bg/obiavi/naemi/grad-sofiya", "imot-v1"}
var imotSale = portal{"imot_sale", "https://www.imot.bg/obiavi/prodazhbi/grad-sofiya", "imot_sale-v1"}
var imotURL = regexp.MustCompile(`^https://www\.imot\.bg/obiava-([12])[a-z]([0-9]{15})-(prodava|dava-pod-naem)-[a-z0-9-]+-grad-sofiya(?:-[a-z0-9-]+)?$`)
var imoti = portal{"imoti", "https://imoti.bg/наеми/di:софия", "imoti-v1"}
var imotiSale = portal{"imoti_sale", "https://imoti.bg/продажби/di:софия", "imoti_sale-v1"}
var imotiURL = regexp.MustCompile(`^https://imoti\.bg/(наеми|продажби)/[\pL0-9_-]+/софия/[\pL0-9_-]+-([1-9][0-9]*)\.htm$`)
var homeSaleURL = regexp.MustCompile(`^https://home2u\.bg/en/property/(?:[a-z0-9-]|%[89a-fA-F][0-9a-fA-F])+/$`)
var homeURL = regexp.MustCompile(`^https://home2u\.bg/en/property/[a-z0-9-]+/$`)
var addressSale = portal{"address_sale", "https://address.bg/sale/sofia/l4451?estateTypes=2,3,4,5,12,15,17,18", "address_sale-v1"}
var bgSale = portal{"bgproperties_sale", "https://www.bulgarianproperties.com/Apartments_in_the_town_of_Sofia/index.html", "bgproperties_sale-v1"}
var homeSale = portal{"home2u_sale", "https://home2u.bg/en/studio-apartments-in-sofia/", "home2u_sale-v1"}
var bgSaleURL = regexp.MustCompile(`^https://www\.bulgarianproperties\.com/[A-Za-z0-9_()-]+_in_Bulgaria/AD([1-9][0-9]*)BG_[A-Za-z0-9_()-]+_for_sale_in_Sofia\.html$`)

func (p portal) sale() bool { return strings.HasSuffix(p.key, "_sale") }

var addressOblast = portal{"address_oblast_sale", "https://address.bg/sale/sofiya/r22?estateTypes=6,15", "address_oblast_sale-v1"}
var bgOblast = portal{"bgproperties_oblast_sale", "https://www.bulgarianproperties.com/Properties_near_the_town_of_Sofia/index.html", "bgproperties_oblast_sale-v1"}
var homeOblast = portal{"home2u_oblast_sale", "https://home2u.bg/en/?offer_type=907&city=1096&property_type=922,925", "home2u_oblast_sale-v1"}
var imotiOblast = portal{"imoti_oblast_sale", "https://imoti.bg/продажби/di:софия-област", "imoti_oblast_sale-v1"}
var imotOblast = portal{"imot_oblast_sale", "https://www.imot.bg/obiavi/prodazhbi/oblast-sofiya", "imot_oblast_sale-v1"}

var imotOblastURL = regexp.MustCompile(`^https://www\.imot\.bg/obiava-(1)[a-z]([0-9]{15})-(prodava)-[a-z0-9-]+-oblast-sofiya-[a-z0-9-]+$`)
var imotiOblastURL = regexp.MustCompile(`^https://imoti\.bg/(продажби)/[\pL0-9_-]+/софия-област/[\pL0-9_-]+-([1-9][0-9]*)\.htm$`)
var bgOblastURL = regexp.MustCompile(`^https://www\.bulgarianproperties\.com/[A-Za-z0-9_()-]+_in_Bulgaria/AD([1-9][0-9]*)BG_[A-Za-z0-9_()-]+_for_sale_(?:near_Sofia|in_[A-Za-z_]+)\.html$`)

func (p portal) oblast() bool { return strings.HasSuffix(p.key, "_oblast_sale") }

func (p portal) imotPattern() *regexp.Regexp {
	if p == imotOblast {
		return imotOblastURL
	}
	return imotURL
}

var regionalKinds = map[portal]*regexp.Regexp{
	addressOblast: regexp.MustCompile(`^(Къща/Вила|Парцел/Терен)$`),
	bgOblast:      regexp.MustCompile(`^(Houses?|Villa|Agricultural land|Investment land|Regulated plot|Industrial plot|Land)$`),
	homeOblast:    regexp.MustCompile(`^(Къща|Парцел/Терен)$`),
	imotiOblast:   regexp.MustCompile(`^(Къща|Вила|Етаж от къща|Парцел|Нива|Земеделска земя)$`),
	imotOblast:    regexp.MustCompile(`^(Къща|Вила|Етаж от къща|Парцел/Терен|Земеделска земя)$`),
}

var portals = map[string]portal{
	addressOblast.key: addressOblast,
	bgOblast.key:      bgOblast,
	homeOblast.key:    homeOblast,
	imotiOblast.key:   imotiOblast,
	imotOblast.key:    imotOblast,
	address.key:       address, bulgarian.key: bulgarian, home2u.key: home2u, addressSale.key: addressSale, bgSale.key: bgSale, homeSale.key: homeSale, imoti.key: imoti, imotiSale.key: imotiSale, imot.key: imot, imotSale.key: imotSale,
}
var bgURL = regexp.MustCompile(`^https://www\.bulgarianproperties\.com/[A-Za-z_]+_in_Bulgaria/AD([1-9][0-9]*)BG_[A-Za-z_]+_for_rent_in_Sofia\.html$`)

type manifest struct {
	Version  string    `json:"version"`
	Search   string    `json:"search"`
	Pages    []int32   `json:"pages"`
	Last     int       `json:"last_page"`
	Total    int       `json:"total"`
	Observed time.Time `json:"observed_at"`
}

// Only accept property photos from the corresponding portal, never its agent avatars.
var coverPaths = map[string]*regexp.Regexp{
	"address":      regexp.MustCompile(`^https://address\.bg/storage/uploads/offers/`),
	"bgproperties": regexp.MustCompile(`^https://static\.bulgarianproperties\.com/property-images/`),
	"imot":         regexp.MustCompile(`^https://(?:imotstatic[1-4]|cdn3)\.focus\.bg/imot/photosimotbg/[12]/[0-9]+/`),
	"imoti":        regexp.MustCompile(`^https://imoti\.bg/assets/offers/(?:small|large)/`),
	"home2u":       regexp.MustCompile(`^https://home2u\.skyholding\.media/[0-9]{4}/[0-9]{2}/`),
}

var coverFile = regexp.MustCompile(`(?i)^[a-z0-9_/%().+-]+\.(jpe?g|webp|png|avif)$`)

func (p portal) cover(raw string) string {
	if raw == "" || len(raw) > 2048 || strings.Contains(raw, "..") {
		return ""
	}
	prefix := coverPaths[strings.TrimSuffix(strings.TrimSuffix(p.key, "_sale"), "_oblast")].FindString(raw)
	if prefix == "" || !coverFile.MatchString(raw[len(prefix):]) {
		return ""
	}
	return raw
}

type observation struct {
	ImageURLs   []string  `json:"image_urls,omitempty"`
	PriceUSD    *string   `json:"price_usd,omitempty"`
	Reposts     []string  `json:"reposts,omitempty"`
	ImageURL    string    `json:"image_url,omitempty"`
	AreaMax     string    `json:"area_max_sqm,omitempty"`
	PriceFrom   bool      `json:"price_from,omitempty"`
	ID          int64     `json:"offer_id"`
	URL         string    `json:"url"`
	Kind        string    `json:"property_type"`
	District    *string   `json:"neighborhood"`
	Area        string    `json:"area_sqm"`
	Price       *string   `json:"price_eur"`
	Floor       *int16    `json:"floor"`
	Lat         *float64  `json:"lat"`
	Lng         *float64  `json:"lng"`
	Geo         string    `json:"geo_source"`
	Transaction string    `json:"transaction"`
	Period      string    `json:"period"`
	Currency    string    `json:"currency"`
	VAT         string    `json:"vat"`
	Scraped     time.Time `json:"scraped_at,omitzero"`
}

type scan struct {
	manifest
	Rows        []observation
	Hash        string
	ArtifactRef string
}

var listingURL = regexp.MustCompile(`^https://address\.bg/[\pL0-9_-]*offer[0-9]+/?$`)
var money = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})\.[0-9]{2}$`)

func validAmount(s string) bool { return money.MatchString(s) && s != "0.00" }
func validLabel(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 640 && !strings.ContainsRune(s, 0)
}
func (o observation) valid(t time.Time, p portal) bool {
	if p.oblast() && (!regionalKinds[p].MatchString(o.Kind) || (p != homeOblast && o.District == nil)) {
		return false
	}
	transaction, period := "rent", "month"
	if p.sale() {
		transaction, period = "sale", "total"
	}
	if p == imot || p == imotSale || p == imotOblast {
		match := p.imotPattern().FindStringSubmatch(o.URL)
		if len(match) != 4 || (match[1] == "1") != p.sale() || (match[3] == "prodava") != p.sale() ||
			match[2] != strconv.FormatInt(o.ID, 10) || o.District == nil || o.Geo != "none" ||
			(o.VAT != "unknown" && o.VAT != "included" && o.VAT != "excluded") || o.PriceFrom || o.AreaMax != "" {
			return false
		}
	} else if p == imoti || p == imotiSale || p == imotiOblast {
		pattern := imotiURL
		if p == imotiOblast {
			pattern = imotiOblastURL
		}
		match := pattern.FindStringSubmatch(o.URL)
		if len(match) != 3 || (match[1] == "продажби") != p.sale() || match[2] != strconv.FormatInt(o.ID, 10) ||
			o.District == nil || o.Geo != "none" || o.VAT != "unknown" || o.PriceFrom || o.AreaMax != "" {
			return false
		}
	} else if p == home2u || p == homeSale || p == homeOblast {
		pattern := homeURL
		if p == homeSale || p == homeOblast {
			pattern = homeSaleURL
		}
		if !pattern.MatchString(o.URL) || o.Geo != "none" || o.Price == nil || (p == home2u && o.District == nil) || o.VAT != "unknown" || o.PriceFrom || o.AreaMax != "" {
			return false
		}
	} else if p == bulgarian || p == bgSale || p == bgOblast {
		pattern := bgURL
		switch p {
		case bgSale:
			pattern = bgSaleURL
		case bgOblast:
			pattern = bgOblastURL
		}
		match := pattern.FindStringSubmatch(o.URL)
		if len(match) != 2 || match[1] != strconv.FormatInt(o.ID, 10) || (o.VAT != "unknown" && o.VAT != "excluded" && o.VAT != "included") || (o.PriceFrom && o.Price == nil) || o.Geo == "search_api" {
			return false
		}
		if o.AreaMax != "" {
			lo, _ := strconv.ParseFloat(o.Area, 64)
			hi, _ := strconv.ParseFloat(o.AreaMax, 64)
			if !validAmount(o.AreaMax) || hi <= lo {
				return false
			}
		}
	} else if !listingURL.MatchString(o.URL) || o.AreaMax != "" || o.PriceFrom || o.VAT != "unknown" {
		return false
	}

	currency := "EUR"
	if o.PriceUSD != nil {
		if (p != imot && p != imotSale && p != imotOblast) || o.Price != nil || !validAmount(*o.PriceUSD) {
			return false
		}
		currency = "USD"
	}
	areaOptional := (p == bgOblast || p == homeOblast || p == bgSale || p == homeSale || p == imot || p == imotSale || p == imotOblast) && o.Area == "" && o.AreaMax == ""
	if o.ID <= 0 || !o.Scraped.Equal(t) || !validLabel(o.Kind) ||
		(o.District != nil && !validLabel(*o.District)) || (!areaOptional && !validAmount(o.Area)) || (o.Price != nil && !validAmount(*o.Price)) ||
		o.Transaction != transaction || o.Period != period || o.Currency != currency {
		return false
	}
	if o.Lat == nil || o.Lng == nil {
		return o.Lat == nil && o.Lng == nil && o.Geo == "none"
	}
	if p.oblast() {
		return p == addressOblast && o.Geo == "search_api" && *o.Lat >= 42 && *o.Lat <= 43.3 && *o.Lng >= 22.4 && *o.Lng <= 24.5
	}
	return (o.Geo == "search_api" || o.Geo == "listing_page") && *o.Lat >= 42.45 && *o.Lat <= 42.95 && *o.Lng >= 23 && *o.Lng <= 23.65
}

// Nullable fields must be explicit. A missing price key could mean schema drift.
func decodeObservation(line []byte, o *observation) bool {
	var fields map[string]json.RawMessage
	if !decode(line, o) || json.Unmarshal(line, &fields) != nil {
		return false
	}
	for _, key := range []string{"area_sqm", "price_eur", "floor", "neighborhood", "lat", "lng"} {
		if fields[key] == nil {
			return false
		}
	}
	return true
}

func decode(line []byte, target any) bool {
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (p portal) parse(r io.Reader) (*scan, error) {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, 2<<20)
	var s scan
	maxPages, maxOffers := 100, 2000
	if p == imot || p == imotSale || p == imotOblast {
		maxPages, maxOffers = 5000, 150000
	} else if p.sale() {
		maxPages, maxOffers = 500, 10000
	}
	if !lines.Scan() || !decode(lines.Bytes(), &s.manifest) || s.Version != p.version || s.Search != p.search ||
		s.Observed.IsZero() || s.Observed.Nanosecond()%1000 != 0 || s.Observed.After(time.Now().Add(time.Minute)) || s.Last != len(s.Pages) || s.Last < 1 || s.Last > maxPages || s.Total < 1 || s.Total > maxOffers {
		return nil, errors.New("invalid scan manifest")
	}
	total := 0
	for _, n := range s.Pages {
		if n < 0 || ((p == imot || p == imotSale || p == imotOblast) && n > 40) || (n == 0 && p != bulgarian && p != imoti && p != imot && !p.sale()) {
			return nil, errors.New("empty page")
		}
		total += int(n)
	}
	if total != s.Total || (p == home2u && s.Last != 2) || (p == homeSale && s.Last < 5) {
		return nil, errors.New("page count mismatch")
	}
	seen := map[int64]bool{}
	for lines.Scan() {
		var o observation
		if len(s.Rows) >= total || !decodeObservation(lines.Bytes(), &o) || !o.valid(s.Observed, p) || seen[o.ID] {
			return nil, fmt.Errorf("invalid or duplicate observation on line %d", len(s.Rows)+2)
		}
		if len(o.Reposts) > 0 {
			if p != imot && p != imotSale && p != imotOblast {
				return nil, errors.New("unexpected reposts")
			}
			for _, link := range o.Reposts {
				m := p.imotPattern().FindStringSubmatch(link)
				if len(m) != 4 || (m[1] == "1") != p.sale() || (m[3] == "prodava") != p.sale() {
					return nil, errors.New("invalid Imot repost URL")
				}
				serial, err := strconv.ParseInt(m[2], 10, 64)
				if err != nil || serial <= o.ID || seen[serial] {
					return nil, errors.New("invalid or duplicate Imot repost")
				}
				seen[serial] = true
			}
		}
		if p == home2u {
			kind := "Магазин"
			if len(s.Rows) >= int(s.Pages[0]) {
				kind = "Офис"
			}
			if o.Kind != kind {
				return nil, errors.New("wrong Home2U category")
			}
		}
		seen[o.ID] = true
		o.ImageURL = p.cover(o.ImageURL)
		if len(o.ImageURLs) > 0 {
			seen := make(map[string]bool)
			urls := make([]string, 0, len(o.ImageURLs))
			for _, raw := range append([]string{o.ImageURL}, o.ImageURLs...) {
				if url := p.cover(raw); url != "" && !seen[url] {
					urls = append(urls, url)
					seen[url] = true
				}
			}
			o.ImageURLs = urls
			if len(urls) > 0 {
				o.ImageURL = urls[0]
			}
		}
		o.Scraped = time.Time{} // exclude the crawl clock from business hashes
		s.Rows = append(s.Rows, o)
	}
	if lines.Err() != nil || len(s.Rows) != total {
		return nil, errors.New("truncated scan")
	}
	data, _ := json.Marshal(s.Rows)
	s.Hash = digest(data)
	return &s, nil
}

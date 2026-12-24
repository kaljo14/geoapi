package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type observation struct {
	id, category, name, issuer, source, reference, evidence, corroboration string
	old, seen                                                              time.Time
	metres                                                                 *float64
}

type batch struct {
	sha      string
	rows     []observation
	excluded int
}

// Reviewed directory issuers can report several operators. A barber's issuer
// is its own domain or the booking service used to confirm that branch.
var directories = map[string]struct {
	category string
	hosts    []string
}{
	"AllThePlaces":       {"grocery store", []string{"mini-mart.bg", "www.billa.bg", "live.api.schwarz", "www.fantastico.bg", "www.kaufland.bg", "burlex.bg", "tmarket.bg"}},
	"Overture / Uberall": {"grocery store", []string{"explore.overturemaps.org"}},
	"MultiSport BG":      {"gym", []string{"locations.mymultisport.bg"}},
	"CoolFit":            {"gym", []string{"coolfit.bg"}},
	"EKO":                {"carwash", []string{"www.eko.bg"}},
	"Shell":              {"carwash", []string{"find.shell.com"}},
	"OMV":                {"carwash", []string{"www.omv.bg"}},
}

var barberHosts = strings.Fields(`
studio24.bg head-hunters.net nvbarbers.eu gogovbarberclub.com superbarber.bg
www.themonopolybarbershop.com zenbarber.bg cutters.bg www.texture-barber.shop
bulgarianmale.com barbervaleri.com barrnatstyle.com undergroundbarber.shop www.friziora.com
www.barbershopkano.com fadecontrol.bg www.midomagichand.com www.blessed-bg.com
kingbarbersofia.com theirishbarbers.com www.blackravenbarbershop.com www.brasnarnicata.bg
thebarbershop.bg almarbrothers.com shavi.bg www.onlycuts.bg barbersmarty.com balkanbarber.com
barberians.bg barbershop-a3.bg studioblades.com`)

func approved(o observation) bool {
	u, err := url.Parse(o.source)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || strings.ContainsAny(o.source, " \\") {
		return false
	}
	if o.category == "barbershop" {
		return o.issuer == u.Host && slices.Contains(barberHosts, u.Host)
	}
	d, ok := directories[o.issuer]
	return ok && d.category == o.category && slices.Contains(d.hosts, u.Host)
}

var (
	placeID  = regexp.MustCompile(`^(ChI[a-zA-Z0-9_-]+|atp:[a-zA-Z0-9_.-]+:[a-zA-Z0-9_.-]+)$`)
	utcStamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?$`)
)

func timestamp(value string) (time.Time, error) {
	if !utcStamp.MatchString(value) {
		return time.Time{}, errors.New("expected UTC timestamp with at most six fractional digits")
	}
	return time.Parse(time.DateTime, value)
}

func entry(fields []string, now time.Time) (observation, error) {
	var o observation
	for i, field := range fields {
		if field != strings.TrimSpace(field) || strings.IndexFunc(field, unicode.IsControl) >= 0 ||
			(field == "" && i != 4 && i != 10 && i != 11) {
			return o, fmt.Errorf("invalid or empty column %d", i+1)
		}
	}
	o.id, o.category, o.name = fields[0], fields[2], fields[3]
	o.issuer, o.source, o.reference, o.evidence, o.corroboration = fields[6], fields[7], fields[8], fields[9], fields[11]
	if !placeID.MatchString(o.id) {
		return o, errors.New("unrecognized place ID")
	}
	if !approved(o) {
		return o, errors.New("unapproved category, issuer or source URL")
	}
	if strings.HasPrefix(o.id, "atp:") && o.issuer == "AllThePlaces" && o.id != "atp:"+o.reference {
		return o, errors.New("operator reference does not match the branch ID")
	}
	var err error
	o.seen, err = timestamp(fields[5])
	if err != nil || o.seen.After(now) {
		return o, errors.New("invalid or future observation time")
	}
	switch fields[1] {
	case "refresh":
		o.old, err = timestamp(fields[4])
		if err != nil || !o.seen.After(o.old) {
			return o, errors.New("expected an observation newer than old_seen")
		}
	case "insert":
		if fields[4] != "" {
			return o, errors.New("unexpected old_seen on historical insert")
		}
	default:
		return o, errors.New("unknown operation")
	}
	if fields[10] != "" {
		d, err := strconv.ParseFloat(fields[10], 64)
		if err != nil || math.IsNaN(d) || math.IsInf(d, 0) || d < 0 {
			return o, errors.New("invalid matching distance")
		}
		o.metres = &d
	}
	return o, nil
}

func readBatch(r io.Reader, now time.Time) (batch, error) {
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return batch{}, err
	}
	if len(data) > limit || !utf8.Valid(data) {
		return batch{}, errors.New("expected a UTF-8 CSV up to 8 MiB")
	}
	b := batch{sha: fmt.Sprintf("%x", sha256.Sum256(data))}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	const header = "place_id,op,category,name,old_seen,seen,issuer,source,reference,evidence,metres,corroboration"
	if got, err := reader.Read(); err != nil || !slices.Equal(got, strings.Split(header, ",")) {
		return batch{}, errors.New("unexpected observations.csv header")
	}
	ids := map[string]bool{}
	refs := map[[2]string]bool{}
	for {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return batch{}, err
		}
		line, _ := reader.FieldPos(0)
		o, err := entry(fields, now)
		if err != nil {
			return batch{}, fmt.Errorf("line %d: %w", line, err)
		}
		ref := [2]string{o.issuer, o.reference}
		if ids[o.id] || refs[ref] {
			return batch{}, fmt.Errorf("line %d: duplicate place or source reference", line)
		}
		ids[o.id], refs[ref] = true, true
		if fields[1] == "insert" {
			b.excluded++
			continue
		}
		b.rows = append(b.rows, o)
	}
	if len(b.rows) == 0 {
		return batch{}, errors.New("no refresh records")
	}
	return b, nil
}

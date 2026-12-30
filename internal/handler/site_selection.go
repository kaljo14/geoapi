package handler

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Optional extensions to schema 1 keep the existing private site and revision
// boundary. The API stores only inputs and observations, never derived metrics.
var siteClock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
var siteDays = regexp.MustCompile(`^([1-9]|[12][0-9]|3[01])$`)

func optionalAmount(value any, positive bool) (float64, bool) {
	raw, ok := value.(string)
	if !ok || raw == "" {
		return 0, ok
	}
	clean := strings.TrimSpace(raw)
	if !siteAmount.MatchString(clean) {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(clean, ",", "."), 64)
	return n, err == nil && (!positive || n > 0)
}

func validSiteSelection(doc siteObject, today string) bool {
	if branch, present := doc["branch"]; present {
		if _, ok := branch.(bool); !ok {
			return false
		}
	}
	if area, present := doc["usableArea"]; present {
		if _, ok := optionalAmount(area, true); !ok {
			return false
		}
	}
	if value, present := doc["plan"]; present {
		p, _ := value.(siteObject)
		profile, _ := p["profile"].(string)
		if !slices.Contains([]string{"coffee", "bakery", "grocery", "salon", "gym", "retail", "office", "warehouse"}, profile) {
			return false
		}
		if _, ok := p["includeEstimate"].(bool); !ok {
			return false
		}
		if !siteStrings(p, "time", "days") || p["time"] != "" && !siteClock.MatchString(p["time"].(string)) ||
			p["days"] != "" && !siteDays.MatchString(p["days"].(string)) {
			return false
		}
		for _, k := range []string{"budget", "contribution", "overhead", "lift", "capacity", "volume"} {
			if _, ok := optionalAmount(p[k], k == "budget" || k == "contribution"); !ok {
				return false
			}
		}
		low, ok1 := optionalAmount(p["lowExtras"], false)
		high, ok2 := optionalAmount(p["highExtras"], false)
		if !ok1 || !ok2 || p["highExtras"] != "" && low > high {
			return false
		}
	}
	if value, present := doc["field"]; present {
		f, _ := value.(siteObject)
		return validSiteField(f, today)
	}
	return true
}

func validSiteField(f siteObject, today string) bool {
	date := func(v any, optional, past bool) bool {
		s, ok := v.(string)
		if !ok {
			return false
		}
		if optional && s == "" {
			return true
		}
		_, err := time.Parse(time.DateOnly, s)
		return err == nil && (!past || s <= today)
	}
	if len(f) != 5 || !date(f["fitout"], true, false) || !date(f["opening"], true, false) ||
		f["opening"] != "" && siteText(f, "fitout") > siteText(f, "opening") {
		return false
	}
	line := func(v any, maxLen int) bool {
		s, ok := v.(string)
		return ok && len(utf16.Encode([]rune(s))) <= maxLen
	}
	name := func(row siteObject) bool { return line(row["name"], 120) && siteText(row, "name") != "" }
	integer := func(v any, low, high float64) bool {
		n, ok := v.(float64)
		return ok && n >= low && n <= high && math.Trunc(n) == n
	}
	oneOf := func(v any, values ...string) bool {
		s, ok := v.(string)
		return ok && slices.Contains(values, s)
	}
	for key, limit := range map[string]int{"counts": 20, "approaches": 5, "notices": 10} {
		rows, ok := f[key].([]any)
		if !ok || len(rows) > limit {
			return false
		}
		for _, v := range rows {
			row, _ := v.(siteObject)
			switch key {
			case "counts":
				clock, _ := row["time"].(string)
				if len(row) != 12 || !sitePoint(row, true) || !date(row["date"], false, true) || !siteClock.MatchString(clock) ||
					!integer(row["minutes"], 1, 180) || !integer(row["passers"], 0, 99999) ||
					!oneOf(row["direction"], "one", "both") || !oneOf(row["weather"], "dry", "wet", "snow", "unknown") ||
					!oneOf(row["queue"], "yes", "no", "unknown") || !oneOf(row["visibility"], "clear", "limited", "unknown") ||
					!line(row["event"], 120) || !line(row["note"], 300) {
					return false
				}
			case "approaches":
				if len(row) != 7 || !sitePoint(row, true) || !sitePoint(siteObject{"lat": row["fromLat"], "lng": row["fromLng"]}, true) ||
					!name(row) || !date(row["walked"], true, true) || !line(row["note"], 300) {
					return false
				}
			case "notices":
				if len(row) != 6 || !name(row) || !oneOf(row["mode"], "walk", "transit", "road", "delivery") ||
					!date(row["from"], false, false) || !date(row["to"], false, false) || siteText(row, "from") > siteText(row, "to") ||
					!date(row["checked"], true, true) || !line(row["source"], 300) {
					return false
				}
			}
		}
	}
	return true
}

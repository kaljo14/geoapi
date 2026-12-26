package handler

import (
	"strings"
	"time"

	"github.com/neofyis/geopulse/scraper"
)

// The portal heading may include a town/village prefix in either language.
// Keep station and resort names distinct from their neighboring towns.
var settlementAliases = func() map[string]string {
	names := map[string]string{
		"gorna vasilica": "Горна Василица", "gara elin pelin": "Гара Елин Пелин",
		"v.z. yarema": "в.з. Ярема", "в.з.ярема": "в.з. Ярема",
		"bankya": "Банкя", "bukhovo": "Бухово", "dolni bogrov": "Долни Богров",
		"mramor": "Мрамор", "voluyak": "Волуяк",
		"гара елин пелин": "Гара Елин Пелин", "мрамор": "Мрамор", "банкя": "Банкя",
	}
	for _, line := range strings.Split(scraper.SofiaOblast, "\n") {
		if bg, en, ok := strings.Cut(line, "|"); ok {
			names[strings.ToLower(bg)] = bg
			names[strings.ToLower(en)] = bg
		}
	}
	aliases := make(map[string]string)
	for name, canonical := range names {
		aliases[name] = canonical
		aliases[strings.ToLower(canonical)] = canonical
		for _, prefix := range []string{"гр.", "гр. ", "city ", "с.", "с. ", "village ", "village of "} {
			label := canonical
			village := strings.HasPrefix(prefix, "с.") || strings.HasPrefix(prefix, "village")
			switch canonical {
			case "Костенец":
				if village {
					label = "с. Костенец"
				} else {
					label = "гр. Костенец"
				}
			case "Елин Пелин":
				if village {
					label = "Гара Елин Пелин"
				}
			}
			aliases[prefix+name] = label
		}
		aliases[name+", city"] = aliases["city "+name]
		aliases[name+" village"] = aliases["village "+name]
	}
	return aliases
}()

func settlementName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	if canonical, ok := settlementAliases[name]; ok {
		return canonical
	}
	return name
}

// Regional sales run every six hours at 02:05 UTC (Imot.bg at 01:05).
// Allow an hour to publish, as for city sales.
func oblastAskingDue(now time.Time, sources []string) map[string]time.Time {
	before := now.UTC().Add(-time.Hour)
	due := make(map[string]time.Time, len(sources))
	for _, source := range sources {
		offset := 2*time.Hour + 5*time.Minute
		if source == "imot_oblast_sale" {
			offset -= time.Hour
		}
		due[source] = before.Add(-offset).Truncate(6 * time.Hour).Add(offset)
	}
	return due
}

// Apply the same settlement and category rules to current and historical rows.
// The full analytics statement contains both sets of property filters.
func oblastQuery(query string) string {
	query = strings.ReplaceAll(query, "neighborhood=@district", "lower(neighborhood)=lower(@district)")
	query = strings.ReplaceAll(query, "neighborhood=f.district", "lower(neighborhood)=lower(f.district)")
	return strings.ReplaceAll(query, "CASE property_type", `CASE property_type
    WHEN 'Парцел' THEN 'Land' WHEN 'Нива' THEN 'Land' WHEN 'Земеделска земя' THEN 'Land'
    WHEN 'Agricultural land' THEN 'Land' WHEN 'Investment land' THEN 'Land'
    WHEN 'Regulated plot' THEN 'Land' WHEN 'Industrial plot' THEN 'Land'`)
}

const oblastFacets = `
 SELECT jsonb_build_object(
   'types',(SELECT jsonb_agg(DISTINCT category ORDER BY category) FROM filtered WHERE lifecycle='active'),
   'areas',coalesce((SELECT jsonb_agg(to_jsonb(a) ORDER BY neighborhood)
       FROM (SELECT neighborhood,count(*) FROM filtered WHERE lifecycle='active'
             AND neighborhood<>'' GROUP BY neighborhood) a),'[]'::jsonb))`

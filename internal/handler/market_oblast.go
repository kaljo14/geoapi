package handler

import (
	"strings"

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
			if canonical == "Костенец" {
				if strings.HasPrefix(prefix, "с.") || strings.HasPrefix(prefix, "village") {
					label = "с. Костенец"
				} else {
					label = "гр. Костенец"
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

// Restrict normalization to regional reads. The city district checks and the
// raw portal labels stored in observations are intentionally unchanged.
func oblastBase() string {
	query := strings.Replace(marketBase, "b.fields->>'neighborhood' AS neighborhood",
		"coalesce(@aliases::jsonb->>lower(b.fields->>'neighborhood'),b.fields->>'neighborhood') AS neighborhood", 1)
	query = strings.Replace(query, "neighborhood=@district", "lower(neighborhood)=lower(@district)", 1)
	return strings.Replace(query, "CASE property_type", `CASE property_type
    WHEN 'Къща' THEN 'Houses' WHEN 'Къща/Вила' THEN 'Houses' WHEN 'Вила' THEN 'Houses'
    WHEN 'Етаж от къща' THEN 'Houses' WHEN 'House' THEN 'Houses' WHEN 'Villa' THEN 'Houses'
    WHEN 'Парцел' THEN 'Land' WHEN 'Нива' THEN 'Land' WHEN 'Земеделска земя' THEN 'Land'
    WHEN 'Agricultural land' THEN 'Land' WHEN 'Investment land' THEN 'Land'
    WHEN 'Regulated plot' THEN 'Land' WHEN 'Industrial plot' THEN 'Land'`, 1)
}

const oblastFacets = `
 SELECT jsonb_build_object(
   'types',(SELECT jsonb_agg(DISTINCT category ORDER BY category) FROM filtered WHERE lifecycle='active'),
   'areas',coalesce((SELECT jsonb_agg(to_jsonb(a) ORDER BY neighborhood)
       FROM (SELECT neighborhood,count(*) FROM filtered WHERE lifecycle='active'
             AND neighborhood<>'' GROUP BY neighborhood) a),'[]'::jsonb))`

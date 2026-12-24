package handler

// The city shop link sometimes names a street even when the ad has no pin.
// Only parse a canonical link bound to this ad. Keep the portal spelling,
// reject block and numbered labels, and never infer a house or a map point.
// This small, detail-only projection can serve already collected listings.
const marketStreetClue = `CASE WHEN p.source='imot' AND p.category='Shop'
    AND p.lifecycle='active' AND p.missing_count=0 AND p.location IS NULL
  THEN (
    SELECT jsonb_build_object('kind',parts[3],'name',replace(parts[4],'-',' '),'source','imot_url')
    FROM regexp_match(p.url,
      '^https://www[.]imot[.]bg/obiava-2[a-z]([0-9]{15})-dava-pod-naem-magazin-grad-sofiya-([a-z0-9]+(?:-[a-z0-9]+)*)-(ul|bul|pl)-([a-z]+(?:-[a-z]+)*)$'
    ) AS clue(parts)
    WHERE parts[1]=p.external_id AND length(parts[4]) BETWEEN 2 AND 65
      AND parts[2] !~ '(^|-)(ul|bul|pl|bl)(-|$)'
      AND parts[4] !~ '(^|-)(ul|bul|pl|bl|nomer|do|sreshtu)(-|$)'
  ) END`

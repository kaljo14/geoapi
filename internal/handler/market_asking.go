package handler

// The projection advances last_seen even when an unchanged Imot observation
// is reused. A later miss or withdrawal advances last_complete_run instead.
// Check the source's scan boundary separately because a scope change need
// not create a new observation. Never read a grouped ad's price history.
const marketAsking = `, ask_current AS (
 SELECT o.current_observation,o.last_seen,
   (SELECT max(r.observed_at) FROM ingestion_runs r
    WHERE r.source=o.source AND r.status='complete'
      AND r.observed_at BETWEEN o.first_seen AND o.last_seen
      AND (r.mode<>'collect' OR r.scope_hash<>seen.scope_hash)) AS reset_at
 FROM offers o CROSS JOIN LATERAL (
   SELECT min(scope_hash) AS scope_hash FROM ingestion_runs
   WHERE source=o.source AND observed_at=o.last_seen AND status='complete'
   HAVING count(*)=1 AND bool_and(mode='collect')
 ) seen
 WHERE o.source=@offerSource AND o.external_id=@offer
), ask_samples AS (
 SELECT b.id,b.observed_at AS at,b.fields,
   CASE WHEN b.fields->>'currency'='EUR' AND b.fields->>'price_usd' IS NULL
     AND NOT coalesce((b.fields->>'price_from')::boolean,false)
     AND b.fields->>'area_max_sqm' IS NULL AND nullif(b.fields->>'area_sqm','')::numeric>0
     AND (b.fields->>'price_eur')::numeric>0 THEN (b.fields->>'price_eur')::numeric END AS amount,
   EXISTS (SELECT FROM offer_events e WHERE e.observation_id=b.id AND e.run_id=b.run_id
           AND e.transition IN ('new','relisted')) AS restart
 FROM offer_observations b JOIN ingestion_runs r ON r.id=b.run_id AND r.source=b.source
   AND r.status='complete' AND r.mode='collect' AND r.observed_at=b.observed_at
 CROSS JOIN ask_current c
 WHERE b.source=@offerSource AND b.external_id=@offer AND b.observed_at<=c.last_seen
   AND (c.reset_at IS NULL OR b.observed_at>c.reset_at)
), ask_pairs AS (
 SELECT id,at,amount,restart,fields AS new_values,lag(fields) OVER w AS old_values,
   lag(at) OVER w AS prior_at,lag(amount) OVER w AS prior_amount
 FROM ask_samples WINDOW w AS (ORDER BY at,id)
), ask_changes AS (
 SELECT id,at,amount,
   CASE WHEN NOT restart AND at>prior_at AND amount IS NOT NULL
     AND (old_values->>'floor' IS NULL)=(new_values->>'floor' IS NULL)
     AND ` + comparableTerms + ` THEN prior_amount END AS previous
 FROM ask_pairs e
), ask_periods AS (
 SELECT *,count(*) FILTER (WHERE previous IS NULL) OVER (ORDER BY at,id) AS episode
 FROM ask_changes
), asking AS (
 SELECT jsonb_build_object(
   'first_at',min(s.at),'last_at',c.last_seen,
   'first_eur',max(s.amount) FILTER (WHERE s.previous IS NULL),'last_eur',latest.amount,
   'first_cut_at',min(s.at) FILTER (WHERE s.amount<s.previous),
   'cuts',count(*) FILTER (WHERE s.amount<s.previous),
   'rises',count(*) FILTER (WHERE s.amount>s.previous)) AS summary
 FROM ask_current c JOIN ask_periods latest ON latest.id=c.current_observation
 JOIN ask_periods s ON s.episode=latest.episode
 WHERE latest.amount IS NOT NULL
   AND NOT EXISTS (SELECT FROM ask_periods newer WHERE (newer.at,newer.id)>(latest.at,latest.id))
 GROUP BY c.last_seen,latest.amount
 HAVING min(s.at)<c.last_seen
)`

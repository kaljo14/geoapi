-- Private candidate sites are independent of offers and public map layers.
CREATE TABLE retail_sites (
  owner_id text NOT NULL,
  site_id uuid NOT NULL,
  revision bigint NOT NULL CHECK (revision > 0),
  document jsonb NOT NULL CHECK (jsonb_typeof(document) = 'object'),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (owner_id, site_id)
);
REVOKE ALL ON retail_sites FROM PUBLIC;

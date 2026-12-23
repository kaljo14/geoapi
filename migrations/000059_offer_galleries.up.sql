-- Detail pages are independent of immutable catalogue observations.
CREATE TABLE offer_galleries (
    source text NOT NULL,
    external_id text NOT NULL,
    canonical_url text NOT NULL,
    image_urls jsonb CHECK (jsonb_typeof(image_urls) = 'array'),
    checked_at timestamptz NOT NULL DEFAULT now(),
    retry_at timestamptz NOT NULL,
    PRIMARY KEY (source, external_id),
    FOREIGN KEY (source, external_id) REFERENCES offers ON DELETE CASCADE
);

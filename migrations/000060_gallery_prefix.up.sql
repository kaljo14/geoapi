-- Existing galleries keep absolute URLs until their next successful refresh.
ALTER TABLE offer_galleries ADD COLUMN image_prefix text;

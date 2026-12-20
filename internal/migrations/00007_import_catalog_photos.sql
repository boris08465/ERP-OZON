-- +goose Up
CREATE TABLE import_catalog_photos (
    company_id bigint NOT NULL REFERENCES import_archives(company_id) ON DELETE CASCADE,
    sku text NOT NULL,
    jpeg bytea NOT NULL,
    PRIMARY KEY (company_id, sku)
);

-- +goose Down
DROP TABLE import_catalog_photos;

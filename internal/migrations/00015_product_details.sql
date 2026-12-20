-- +goose Up
ALTER TABLE products ALTER COLUMN category_id DROP NOT NULL;
ALTER TABLE company_products ALTER COLUMN category_id DROP NOT NULL,
    ADD COLUMN description text NOT NULL DEFAULT '',
    ADD COLUMN ozon_url text NOT NULL DEFAULT '',
    ADD COLUMN photo_jpeg bytea;

-- +goose Down
ALTER TABLE company_products ALTER COLUMN category_id SET NOT NULL,
    DROP COLUMN description, DROP COLUMN ozon_url, DROP COLUMN photo_jpeg;
ALTER TABLE products ALTER COLUMN category_id SET NOT NULL;

-- +goose Up
ALTER TABLE inbound_shipments ADD COLUMN unit_code_date date;
ALTER TABLE company_products ADD COLUMN catalog_number bigint GENERATED ALWAYS AS IDENTITY UNIQUE;

CREATE TABLE inventory_code_counters (
    code_date date NOT NULL,
    catalog_number bigint NOT NULL REFERENCES company_products(catalog_number),
    last_number bigint NOT NULL CHECK (last_number > 0),
    PRIMARY KEY (code_date, catalog_number)
);

-- +goose Down
-- Codes already printed must retain their counters on any application rollback.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM inventory_code_counters) THEN
        RAISE EXCEPTION 'Cannot remove counters after issuing unit codes';
    END IF;
END
$$;
-- +goose StatementEnd
DROP TABLE inventory_code_counters;
ALTER TABLE company_products DROP COLUMN catalog_number;
ALTER TABLE inbound_shipments DROP COLUMN unit_code_date;

-- +goose Up
ALTER TABLE inbound_shipments
    ADD COLUMN annex_number text,
    ADD COLUMN annex_locked boolean NOT NULL DEFAULT false;

ALTER TABLE inventory_code_counters ADD COLUMN annex_number text;
UPDATE inventory_code_counters SET annex_number='DOC-' || to_char(code_date, 'YYYYMMDD');
ALTER TABLE inventory_code_counters
    DROP CONSTRAINT inventory_code_counters_pkey,
    DROP COLUMN code_date,
    ALTER COLUMN annex_number SET NOT NULL,
    ADD PRIMARY KEY (annex_number,catalog_number);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM inbound_shipments WHERE annex_number IS NOT NULL) THEN
        RAISE EXCEPTION 'Cannot remove annex numbers from recorded shipments';
    END IF;
END
$$;
-- +goose StatementEnd
ALTER TABLE inventory_code_counters ADD COLUMN code_date date;
UPDATE inventory_code_counters SET code_date=to_date(right(annex_number,8), 'YYYYMMDD');
ALTER TABLE inventory_code_counters
    DROP CONSTRAINT inventory_code_counters_pkey,
    DROP COLUMN annex_number,
    ALTER COLUMN code_date SET NOT NULL,
    ADD PRIMARY KEY (code_date,catalog_number);
ALTER TABLE inbound_shipments DROP COLUMN annex_locked, DROP COLUMN annex_number;

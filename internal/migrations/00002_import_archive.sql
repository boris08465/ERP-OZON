-- +goose Up
CREATE TABLE import_archives (
    company_id bigint PRIMARY KEY REFERENCES companies(id),
    store_id text NOT NULL UNIQUE,
    registry jsonb NOT NULL,
    store jsonb NOT NULL,
    source_sha256 text NOT NULL,
    snapshot jsonb NOT NULL,
    imported_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE inventory_units
    ADD CONSTRAINT inventory_units_company_code_key UNIQUE (company_id, code),
    DROP CONSTRAINT inventory_units_code_key,
    DROP CONSTRAINT inventory_units_status_check,
    ADD CONSTRAINT inventory_units_status_check
        CHECK (status IN ('available', 'written_off', 'sold_ozon', 'unlocated'));
CREATE UNIQUE INDEX inventory_units_erp_code_key ON inventory_units (code);
CREATE INDEX stock_movements_unit_history ON stock_movements (unit_id, id DESC);

ALTER TABLE stock_documents
    DROP CONSTRAINT stock_documents_kind_check,
    ADD CONSTRAINT stock_documents_kind_check
        CHECK (kind IN ('receive', 'move', 'writeoff', 'correct', 'opening', 'imported_move'));

ALTER TABLE inbound_shipments
    ADD COLUMN shipment_date date,
    DROP CONSTRAINT inbound_shipments_goods_payment_check,
    DROP CONSTRAINT inbound_shipments_logistics_payment_check,
    ADD CONSTRAINT inbound_shipments_goods_payment_check
        CHECK (goods_payment IN ('unpaid', 'planned', 'paid', 'unknown')),
    ADD CONSTRAINT inbound_shipments_logistics_payment_check
        CHECK (logistics_payment IN ('unpaid', 'planned', 'paid', 'unknown'));

-- +goose Down
ALTER TABLE inbound_shipments
    DROP COLUMN shipment_date,
    DROP CONSTRAINT inbound_shipments_goods_payment_check,
    DROP CONSTRAINT inbound_shipments_logistics_payment_check,
    ADD CONSTRAINT inbound_shipments_goods_payment_check
        CHECK (goods_payment IN ('unpaid', 'planned', 'paid')),
    ADD CONSTRAINT inbound_shipments_logistics_payment_check
        CHECK (logistics_payment IN ('unpaid', 'planned', 'paid'));

ALTER TABLE stock_documents
    DROP CONSTRAINT stock_documents_kind_check,
    ADD CONSTRAINT stock_documents_kind_check CHECK (kind IN ('receive', 'move', 'writeoff', 'correct'));

DROP INDEX stock_movements_unit_history;
DROP INDEX inventory_units_erp_code_key;
ALTER TABLE inventory_units
    ADD CONSTRAINT inventory_units_code_key UNIQUE (code),
    DROP CONSTRAINT inventory_units_company_code_key,
    DROP CONSTRAINT inventory_units_status_check,
    ADD CONSTRAINT inventory_units_status_check CHECK (status IN ('available', 'written_off'));

DROP TABLE import_archives;

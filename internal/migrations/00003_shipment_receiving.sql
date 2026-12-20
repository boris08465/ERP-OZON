-- +goose Up
INSERT INTO warehouses (name) VALUES ('Мой склад') ON CONFLICT (name) DO NOTHING;

ALTER TABLE inventory_units
    ADD COLUMN inbound_shipment_id bigint,
    ADD COLUMN received_at timestamptz,
    ADD CONSTRAINT inventory_units_shipment_fk
        FOREIGN KEY (inbound_shipment_id, company_id) REFERENCES inbound_shipments (id, company_id),
    DROP CONSTRAINT inventory_units_status_check,
    ADD CONSTRAINT inventory_units_status_check
        CHECK (status IN ('available', 'written_off', 'sold_ozon', 'unlocated', 'expected')),
    ADD CONSTRAINT inventory_units_receiving_check CHECK (
        (inbound_shipment_id IS NULL AND status <> 'expected' AND received_at IS NULL)
        OR (inbound_shipment_id IS NOT NULL AND ((status = 'expected') = (received_at IS NULL)))
    );

CREATE INDEX inventory_units_inbound_shipment ON inventory_units (inbound_shipment_id, id)
    WHERE inbound_shipment_id IS NOT NULL;
CREATE INDEX stock_documents_shipment ON stock_documents (shipment_id)
    WHERE shipment_id IS NOT NULL;

-- +goose Down
DROP INDEX stock_documents_shipment;
DROP INDEX inventory_units_inbound_shipment;
ALTER TABLE inventory_units
    DROP CONSTRAINT inventory_units_receiving_check,
    DROP CONSTRAINT inventory_units_shipment_fk,
    DROP CONSTRAINT inventory_units_status_check,
    ADD CONSTRAINT inventory_units_status_check
        CHECK (status IN ('available', 'written_off', 'sold_ozon', 'unlocated')),
    DROP COLUMN received_at,
    DROP COLUMN inbound_shipment_id;

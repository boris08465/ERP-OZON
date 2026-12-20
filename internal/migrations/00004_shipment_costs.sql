-- +goose Up
ALTER TABLE inbound_shipments
    ADD COLUMN goods_cost_cny numeric(16, 2) CHECK (goods_cost_cny >= 0),
    ADD COLUMN logistics_cost_cny numeric(16, 2) CHECK (logistics_cost_cny >= 0),
    ADD COLUMN goods_exchange_rate numeric(12, 6),
    ADD COLUMN logistics_exchange_rate numeric(12, 6),
    ADD CONSTRAINT goods_exchange_rate_for_payment CHECK (
        goods_exchange_rate IS NULL OR
        (goods_exchange_rate > 0 AND goods_payment = 'paid' AND goods_cost_cny IS NOT NULL)
    ),
    ADD CONSTRAINT logistics_exchange_rate_for_payment CHECK (
        logistics_exchange_rate IS NULL OR
        (logistics_exchange_rate > 0 AND logistics_payment = 'paid' AND logistics_cost_cny IS NOT NULL)
    );

-- Imported lot prices and freight charges are in CNY. Exchange rates are
-- used for costing and do not establish that a payment has been made.
WITH costs AS (
    SELECT a.company_id, 'Архив · партия ' || (lot->>'id') AS reference,
        goods.total AS goods_cost_cny, freight.total AS logistics_cost_cny
    FROM import_archives a
    CROSS JOIN LATERAL jsonb_array_elements(a.snapshot->'lots') AS lot
    CROSS JOIN LATERAL (
        SELECT CASE WHEN bool_and(coalesce(price > 0, false)) THEN round(sum(qty * price), 2) END AS total
        FROM jsonb_to_recordset(lot->'items') AS item(qty numeric, price numeric)
        WHERE qty > 0
    ) AS goods
    CROSS JOIN LATERAL (
        SELECT nullif(round(sum(charge::numeric), 2), 0) AS total
        FROM jsonb_array_elements(lot->'charges') AS charge
    ) AS freight
)
UPDATE inbound_shipments s
SET goods_cost_cny = costs.goods_cost_cny, logistics_cost_cny = costs.logistics_cost_cny
FROM costs WHERE s.company_id = costs.company_id AND s.reference = costs.reference;

-- +goose Down
ALTER TABLE inbound_shipments
    DROP CONSTRAINT goods_exchange_rate_for_payment,
    DROP CONSTRAINT logistics_exchange_rate_for_payment,
    DROP COLUMN goods_exchange_rate,
    DROP COLUMN logistics_exchange_rate,
    DROP COLUMN goods_cost_cny,
    DROP COLUMN logistics_cost_cny;

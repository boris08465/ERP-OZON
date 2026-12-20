-- +goose Up
CREATE TABLE company_products (
    company_id bigint NOT NULL REFERENCES companies,
    product_id bigint NOT NULL REFERENCES products,
    name text NOT NULL,
    barcode text CHECK (barcode NOT LIKE 'U-%'),
    category_id bigint NOT NULL REFERENCES categories,
    PRIMARY KEY (company_id, product_id),
    UNIQUE (company_id, barcode)
);

WITH memberships AS (
    SELECT company_id, product_id FROM inventory_units
    UNION
    SELECT a.company_id, p.id
    FROM import_archives a
    CROSS JOIN LATERAL jsonb_array_elements(a.snapshot->'catalog') item
    JOIN products p ON p.sku = upper(btrim(item->>'sku'))
    UNION
    SELECT a.company_id, p.id
    FROM audit_logs a JOIN products p ON p.id::text = a.detail->>'id'
    WHERE a.action = 'products_created' AND a.company_id IS NOT NULL
    UNION
    SELECT c.id, p.id FROM products p CROSS JOIN companies c
    WHERE (SELECT count(*) FROM companies) = 1
)
INSERT INTO company_products (company_id, product_id, name, barcode, category_id)
SELECT m.company_id, p.id, p.name, p.barcode, p.category_id
FROM memberships m JOIN products p ON p.id=m.product_id;

ALTER TABLE inventory_units ADD CONSTRAINT inventory_units_company_product_fk
    FOREIGN KEY (company_id, product_id) REFERENCES company_products (company_id, product_id);

-- +goose Down
ALTER TABLE inventory_units DROP CONSTRAINT inventory_units_company_product_fk;
DROP TABLE company_products;

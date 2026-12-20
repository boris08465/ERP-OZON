-- +goose Up
ALTER TABLE companies ADD COLUMN parent_company_id bigint REFERENCES companies;
UPDATE companies c
SET parent_company_id = original.company_id
FROM import_archives test
JOIN import_archives original ON original.store_id=test.store->>'sourceId'
WHERE test.company_id=c.id AND test.store->>'kind'='test' AND original.company_id<>c.id;

ALTER TABLE companies
    ADD COLUMN catalog_company_id bigint GENERATED ALWAYS AS (coalesce(parent_company_id,id)) STORED,
    ADD CONSTRAINT companies_catalog_key UNIQUE (id,catalog_company_id);

ALTER TABLE categories
    ADD COLUMN company_id bigint REFERENCES companies,
    DROP CONSTRAINT categories_name_key,
    ADD CONSTRAINT categories_company_name_key UNIQUE (company_id,name),
    ADD CONSTRAINT categories_company_id_key UNIQUE (company_id,id);

CREATE TEMP TABLE category_owners ON COMMIT DROP AS
SELECT c.catalog_company_id AS company_id, category.name
FROM company_products cp
JOIN companies c ON c.id=cp.company_id
JOIN categories category ON category.id=cp.category_id
UNION
SELECT c.catalog_company_id, category.name
FROM audit_logs a JOIN companies c ON c.id=a.company_id
JOIN categories category ON category.id::text=a.detail->>'id'
WHERE a.action='categories_created'
UNION
SELECT c.catalog_company_id, 'Бензиновый генератор'
FROM company_products cp JOIN companies c ON c.id=cp.company_id
JOIN categories category ON category.id=cp.category_id
WHERE category.name IN ('Дизельный генератор','Двухтопливный генератор')
  AND EXISTS (SELECT 1 FROM categories seed WHERE seed.name='Бензиновый генератор');

INSERT INTO categories (company_id,name) SELECT company_id,name FROM category_owners;

-- A matching card from the working catalog has priority over its test copy.
CREATE TEMP TABLE legal_catalog ON COMMIT DROP AS
SELECT DISTINCT ON (owner.catalog_company_id,cp.product_id)
    owner.catalog_company_id AS company_id,cp.product_id,cp.name,cp.barcode,replacement.id AS category_id
FROM company_products cp
JOIN companies owner ON owner.id=cp.company_id
JOIN categories original ON original.id=cp.category_id
JOIN categories replacement ON replacement.company_id=owner.catalog_company_id AND replacement.name=original.name
ORDER BY owner.catalog_company_id,cp.product_id,(cp.company_id=owner.catalog_company_id) DESC,cp.company_id;

-- Keep a working catalog barcode if a test-only card used the same barcode.
WITH duplicate_barcodes AS (
    SELECT lc.company_id,lc.product_id,row_number() OVER (
        PARTITION BY lc.company_id,lc.barcode ORDER BY (owner.product_id IS NOT NULL) DESC,lc.product_id
    ) AS priority
    FROM legal_catalog lc
    LEFT JOIN company_products owner ON owner.company_id=lc.company_id AND owner.product_id=lc.product_id
    WHERE lc.barcode IS NOT NULL
)
UPDATE legal_catalog lc SET barcode=NULL FROM duplicate_barcodes d
WHERE d.company_id=lc.company_id AND d.product_id=lc.product_id AND d.priority>1;

INSERT INTO company_products (company_id,product_id,name,barcode,category_id)
SELECT company_id,product_id,name,barcode,category_id FROM legal_catalog
ON CONFLICT (company_id,product_id) DO UPDATE SET category_id=excluded.category_id;

ALTER TABLE inventory_units ADD COLUMN catalog_company_id bigint;
UPDATE inventory_units i SET catalog_company_id=c.catalog_company_id FROM companies c WHERE c.id=i.company_id;
ALTER TABLE inventory_units
    ALTER COLUMN catalog_company_id SET NOT NULL,
    DROP CONSTRAINT inventory_units_company_product_fk,
    ADD CONSTRAINT inventory_units_catalog_owner_fk FOREIGN KEY (company_id,catalog_company_id)
        REFERENCES companies (id,catalog_company_id),
    ADD CONSTRAINT inventory_units_catalog_product_fk FOREIGN KEY (catalog_company_id,product_id)
        REFERENCES company_products (company_id,product_id);

DELETE FROM company_products cp USING companies c
WHERE c.id=cp.company_id AND c.catalog_company_id<>cp.company_id;
ALTER TABLE company_products ADD CONSTRAINT company_products_catalog_category_fk
    FOREIGN KEY (company_id,category_id) REFERENCES categories (company_id,id);

CREATE TABLE stores (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    company_id bigint NOT NULL REFERENCES companies,
    accounting_company_id bigint NOT NULL,
    name text NOT NULL,
    UNIQUE (company_id,name),
    UNIQUE (company_id,id),
    FOREIGN KEY (accounting_company_id,company_id) REFERENCES companies (id,catalog_company_id)
);

CREATE TABLE store_products (
    company_id bigint NOT NULL,
    store_id bigint NOT NULL,
    product_id bigint NOT NULL,
    PRIMARY KEY (company_id,store_id,product_id),
    FOREIGN KEY (company_id,store_id) REFERENCES stores (company_id,id),
    FOREIGN KEY (company_id,product_id) REFERENCES company_products (company_id,product_id)
);
CREATE INDEX store_products_product_idx ON store_products (company_id,product_id);

CREATE TEMP TABLE imported_stores ON COMMIT DROP AS
SELECT a.company_id AS accounting_company_id,c.catalog_company_id AS company_id,channel.name
FROM import_archives a JOIN companies c ON c.id=a.company_id
CROSS JOIN LATERAL (
    SELECT nullif(btrim(item.name),'') AS name
    FROM jsonb_array_elements_text(
        CASE WHEN jsonb_typeof(a.snapshot->'salesChannels')='array' THEN a.snapshot->'salesChannels' ELSE '[]'::jsonb END
    ) item(name)
    UNION
    SELECT nullif(btrim(item->>'shop'),'') FROM jsonb_array_elements(a.snapshot->'catalog') item
) channel WHERE channel.name IS NOT NULL
UNION
SELECT a.company_id,c.catalog_company_id,coalesce(nullif(btrim(a.store->>'name'),''),c.name)
FROM import_archives a JOIN companies c ON c.id=a.company_id
WHERE coalesce(a.snapshot->'salesChannels','[]'::jsonb) IN ('[]'::jsonb,'null'::jsonb)
  AND NOT EXISTS (
    SELECT 1 FROM jsonb_array_elements(a.snapshot->'catalog') item WHERE nullif(btrim(item->>'shop'),'') IS NOT NULL
  );

INSERT INTO stores (company_id,accounting_company_id,name)
SELECT company_id,accounting_company_id,name FROM imported_stores ORDER BY accounting_company_id,name;

WITH store_counts AS (
    SELECT accounting_company_id,count(*) AS total FROM stores GROUP BY accounting_company_id
)
INSERT INTO store_products (company_id,store_id,product_id)
SELECT DISTINCT s.company_id,s.id,p.id
FROM import_archives a
CROSS JOIN LATERAL jsonb_array_elements(a.snapshot->'catalog') item
JOIN products p ON p.sku=upper(btrim(item->>'sku'))
JOIN stores s ON s.accounting_company_id=a.company_id
JOIN store_counts n ON n.accounting_company_id=s.accounting_company_id
JOIN company_products cp ON cp.company_id=s.company_id AND cp.product_id=p.id
WHERE s.name=btrim(item->>'shop') OR (n.total=1 AND nullif(btrim(item->>'shop'),'') IS NULL);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    RAISE EXCEPTION 'Restore the pre-migration backup to roll back the legal entity catalog';
END
$$;
-- +goose StatementEnd

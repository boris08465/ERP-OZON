-- +goose Up
CREATE TABLE companies(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL UNIQUE);
CREATE TABLE users(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, login text NOT NULL UNIQUE, password_hash text NOT NULL, system_admin boolean NOT NULL DEFAULT false);
CREATE TABLE user_companies(user_id bigint REFERENCES users, company_id bigint REFERENCES companies, role text NOT NULL CHECK(role IN ('admin','warehouse')), PRIMARY KEY(user_id, company_id));
CREATE TABLE sessions(token_hash bytea PRIMARY KEY, user_id bigint NOT NULL REFERENCES users, expires_at timestamptz NOT NULL);
CREATE TABLE categories(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL UNIQUE);
CREATE TABLE products(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL, sku text NOT NULL UNIQUE, barcode text UNIQUE CHECK(barcode NOT LIKE 'U-%'), category_id bigint NOT NULL REFERENCES categories);
CREATE TABLE warehouses(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name text NOT NULL UNIQUE);
CREATE SEQUENCE inventory_code MAXVALUE 999999999999 NO CYCLE;
CREATE TABLE inventory_units(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 code text NOT NULL UNIQUE DEFAULT ('U-' || lpad(nextval('inventory_code')::text,12,'0')),
 company_id bigint NOT NULL REFERENCES companies,
 product_id bigint NOT NULL REFERENCES products,
 warehouse_id bigint NOT NULL REFERENCES warehouses,
 serial text,
 status text NOT NULL DEFAULT 'available' CHECK(status IN ('available','written_off')),
 version integer NOT NULL DEFAULT 1
);
CREATE INDEX units_by_company ON inventory_units(company_id,warehouse_id,product_id,status);
CREATE TABLE inbound_shipments(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 company_id bigint NOT NULL REFERENCES companies,
 reference text NOT NULL,
 goods_payment text NOT NULL DEFAULT 'unpaid' CHECK(goods_payment IN ('unpaid','planned','paid')),
 logistics_payment text NOT NULL DEFAULT 'unpaid' CHECK(logistics_payment IN ('unpaid','planned','paid')),
 UNIQUE(company_id,reference), UNIQUE(id,company_id)
);
CREATE TABLE stock_documents(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 company_id bigint NOT NULL REFERENCES companies,
 actor_id bigint NOT NULL REFERENCES users,
 kind text NOT NULL CHECK(kind IN ('receive','move','writeoff','correct')),
 source_id bigint REFERENCES warehouses,
 destination_id bigint REFERENCES warehouses,
 shipment_id bigint,
 reason text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(shipment_id,company_id) REFERENCES inbound_shipments(id,company_id)
);
CREATE TABLE stock_movements(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 document_id bigint NOT NULL REFERENCES stock_documents,
 unit_id bigint NOT NULL REFERENCES inventory_units,
 before_warehouse bigint REFERENCES warehouses,
 after_warehouse bigint NOT NULL REFERENCES warehouses,
 before_status text,
 after_status text NOT NULL,
 after_version integer NOT NULL,
 reverses_id bigint UNIQUE REFERENCES stock_movements,
 UNIQUE(document_id,unit_id)
);
CREATE INDEX movements_by_unit ON stock_movements(unit_id,id);
CREATE TABLE operation_requests(
 company_id bigint NOT NULL REFERENCES companies,
 kind text NOT NULL,
 request_key text NOT NULL,
 request_hash bytea NOT NULL,
 document_id bigint REFERENCES stock_documents,
 PRIMARY KEY(company_id,kind,request_key)
);
CREATE TABLE label_jobs(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 company_id bigint NOT NULL REFERENCES companies,
 actor_id bigint NOT NULL REFERENCES users,
 template_version integer NOT NULL,
 snapshot jsonb NOT NULL,
 pdf bytea NOT NULL,
 source_id bigint REFERENCES label_jobs,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE label_confirmations(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, job_id bigint NOT NULL REFERENCES label_jobs, actor_id bigint NOT NULL REFERENCES users, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE audit_logs(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, company_id bigint REFERENCES companies, actor_id bigint NOT NULL REFERENCES users, action text NOT NULL, detail jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX audit_by_company ON audit_logs(company_id,id);
-- +goose Down
DROP TABLE audit_logs,label_confirmations,label_jobs,operation_requests,stock_movements,stock_documents,inbound_shipments,inventory_units,warehouses,products,categories,sessions,user_companies,users,companies;
DROP SEQUENCE inventory_code;

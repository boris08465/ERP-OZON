-- +goose Up
CREATE TABLE label_files (
    hash bytea PRIMARY KEY,
    pdf bytea NOT NULL
);

INSERT INTO label_files (hash, pdf)
SELECT sha256(pdf), pdf FROM label_jobs
ON CONFLICT (hash) DO NOTHING;

ALTER TABLE label_jobs
    ADD COLUMN file_hash bytea REFERENCES label_files (hash),
    ADD COLUMN shipment_id bigint,
    ADD COLUMN print_offset integer,
    ADD COLUMN selected_sku text,
    ADD COLUMN print_key bytea,
    ADD CONSTRAINT label_jobs_shipment_fk
        FOREIGN KEY (shipment_id, company_id) REFERENCES inbound_shipments (id, company_id),
    ADD CONSTRAINT label_jobs_print_key UNIQUE (company_id, print_key);

UPDATE label_jobs SET file_hash = sha256(pdf);
ALTER TABLE label_jobs ALTER COLUMN file_hash SET NOT NULL, DROP COLUMN pdf;
CREATE INDEX label_jobs_company_history ON label_jobs (company_id, id DESC);

ALTER TABLE label_confirmations
    ADD COLUMN request_key text,
    ADD CONSTRAINT label_confirmations_request_key UNIQUE (job_id, actor_id, request_key);
CREATE INDEX label_confirmations_job_history ON label_confirmations (job_id, id DESC);

-- +goose Down
DROP INDEX label_confirmations_job_history;
ALTER TABLE label_confirmations
    DROP CONSTRAINT label_confirmations_request_key,
    DROP COLUMN request_key;

DROP INDEX label_jobs_company_history;
ALTER TABLE label_jobs ADD COLUMN pdf bytea;
UPDATE label_jobs j SET pdf = f.pdf FROM label_files f WHERE f.hash = j.file_hash;
ALTER TABLE label_jobs
    ALTER COLUMN pdf SET NOT NULL,
    DROP CONSTRAINT label_jobs_shipment_fk,
    DROP CONSTRAINT label_jobs_print_key,
    DROP COLUMN file_hash,
    DROP COLUMN shipment_id,
    DROP COLUMN print_offset,
    DROP COLUMN selected_sku,
    DROP COLUMN print_key;
DROP TABLE label_files;

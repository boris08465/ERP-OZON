-- +goose Up
ALTER TABLE stock_documents DROP CONSTRAINT stock_documents_kind_check,
    ADD CONSTRAINT stock_documents_kind_check
        CHECK (kind IN ('receive','move','writeoff','correct','opening','imported_move','initial_stock'));

ALTER TABLE label_jobs ADD COLUMN initial_stock_document_id bigint REFERENCES stock_documents;

-- +goose Down
ALTER TABLE stock_documents DROP CONSTRAINT stock_documents_kind_check,
    ADD CONSTRAINT stock_documents_kind_check
        CHECK (kind IN ('receive','move','writeoff','correct','opening','imported_move'));
ALTER TABLE label_jobs DROP COLUMN initial_stock_document_id;

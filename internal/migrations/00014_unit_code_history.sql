-- +goose Up
CREATE TABLE inventory_unit_codes (
    company_id bigint NOT NULL REFERENCES companies,
    code text NOT NULL,
    unit_id bigint NOT NULL REFERENCES inventory_units ON DELETE CASCADE,
    PRIMARY KEY (company_id,code)
);
INSERT INTO inventory_unit_codes (company_id,code,unit_id) SELECT company_id,code,id FROM inventory_units;

-- +goose StatementBegin
CREATE FUNCTION remember_inventory_unit_code() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO inventory_unit_codes (company_id,code,unit_id) VALUES (NEW.company_id,NEW.code,NEW.id)
    ON CONFLICT (company_id,code) DO UPDATE SET unit_id=excluded.unit_id
    WHERE inventory_unit_codes.unit_id=excluded.unit_id;
    IF NOT FOUND THEN
        RAISE unique_violation USING MESSAGE='Inventory code belongs to a different unit';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER remember_inventory_unit_code
    AFTER INSERT OR UPDATE OF code ON inventory_units
    FOR EACH ROW EXECUTE FUNCTION remember_inventory_unit_code();

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM inventory_unit_codes c JOIN inventory_units i ON i.id=c.unit_id WHERE c.code<>i.code) THEN
        RAISE EXCEPTION 'Cannot remove codes from existing inventory labels';
    END IF;
END
$$;
-- +goose StatementEnd
DROP TRIGGER remember_inventory_unit_code ON inventory_units;
DROP FUNCTION remember_inventory_unit_code();
DROP TABLE inventory_unit_codes;

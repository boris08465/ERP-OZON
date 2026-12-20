-- +goose Up
ALTER TABLE inventory_units ALTER COLUMN warehouse_id DROP NOT NULL;
UPDATE inventory_units SET warehouse_id = NULL WHERE status = 'expected';
ALTER TABLE inventory_units ADD CONSTRAINT inventory_units_location_check
    CHECK ((warehouse_id IS NULL) = (status = 'expected'));

ALTER TABLE stock_movements ALTER COLUMN after_warehouse DROP NOT NULL;
UPDATE stock_movements SET after_warehouse = NULL WHERE after_status = 'expected';
ALTER TABLE stock_movements ADD CONSTRAINT stock_movements_location_check
    CHECK ((after_warehouse IS NULL) = (after_status = 'expected'));

-- +goose Down
ALTER TABLE stock_movements DROP CONSTRAINT stock_movements_location_check;
UPDATE stock_movements SET after_warehouse = (SELECT id FROM warehouses WHERE name = 'Мой склад')
WHERE after_warehouse IS NULL;
ALTER TABLE stock_movements ALTER COLUMN after_warehouse SET NOT NULL;

ALTER TABLE inventory_units DROP CONSTRAINT inventory_units_location_check;
UPDATE inventory_units SET warehouse_id = (SELECT id FROM warehouses WHERE name = 'Мой склад')
WHERE warehouse_id IS NULL;
ALTER TABLE inventory_units ALTER COLUMN warehouse_id SET NOT NULL;

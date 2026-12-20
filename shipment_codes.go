package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

var shipmentUnitCodePattern = regexp.MustCompile(`^.+-[0-9]{3,}-[A-Z]{2,}[0-9]{3}$`)
var unitCodeSerialPattern = regexp.MustCompile(`^[A-Z]{2,}[0-9]{3}$`)

func isShipmentUnitCode(code string) bool {
	return shipmentUnitCodePattern.MatchString(code)
}

func isERPUnitCode(code string) bool {
	return strings.HasPrefix(code, "U-") || isShipmentUnitCode(code)
}

func lockShipmentAnnex(ctx context.Context, tx pgx.Tx, company, shipment int64) (string, error) {
	var annex string
	err := tx.QueryRow(ctx, `UPDATE inbound_shipments SET annex_locked=true
		WHERE company_id=$1 AND id=$2 AND annex_number IS NOT NULL RETURNING annex_number`, company, shipment).Scan(&annex)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", bad("Укажите номер приложения в карточке поставки")
	}
	return annex, err
}

func reserveUnitNumbers(ctx context.Context, tx pgx.Tx, annex string, catalogNumber int64, quantity int) (int64, error) {
	var start int64
	err := tx.QueryRow(ctx, `INSERT INTO inventory_code_counters (annex_number,catalog_number,last_number)
		VALUES ($1,$2,$3)
		ON CONFLICT (annex_number,catalog_number) DO UPDATE
		SET last_number=inventory_code_counters.last_number+excluded.last_number
		RETURNING last_number-($3::bigint-1)`, annex, catalogNumber, quantity).Scan(&start)
	return start, err
}

func formatShipmentUnitCode(annex string, catalogNumber, number int64) string {
	// Each group covers 1,000 units. The final unit uses the suffix 000.
	group := (number-1)/1000 + 27 // AA is the 27th group in the alphabetic sequence.
	var letters []byte
	for group > 0 {
		group--
		letters = append(letters, byte('A'+group%26))
		group /= 26
	}
	slices.Reverse(letters)
	return fmt.Sprintf("%s-%03d-%s%03d", annex, catalogNumber, letters, number%1000)
}

func newInventoryCodes(ctx context.Context, tx pgx.Tx, prefix string, catalogNumber int64, count int) ([]string, error) {
	first, err := reserveUnitNumbers(ctx, tx, prefix, catalogNumber, count)
	if err != nil {
		return nil, err
	}
	codes := make([]string, count)
	for index := range codes {
		codes[index] = formatShipmentUnitCode(prefix, catalogNumber, first+int64(index))
	}
	return codes, nil
}

func refreshShipmentUnitCodes(ctx context.Context, tx pgx.Tx, company, shipment int64, annex string) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT i.id,i.product_id,cp.catalog_number,i.code
		FROM (
			SELECT DISTINCT units.id FROM inbound_shipments s
			CROSS JOIN LATERAL (`+shipmentReceiptUnits+`) units
			WHERE s.company_id=$1 AND s.id=$2
		) shipment_units
		JOIN inventory_units i ON i.id=shipment_units.id
		JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
		ORDER BY i.id FOR UPDATE OF i`, company, shipment)
	if err != nil {
		return false, err
	}
	type unitCode struct {
		id, productID, catalogNumber int64
		code                         string
	}
	units, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (unitCode, error) {
		var unit unitCode
		err := row.Scan(&unit.id, &unit.productID, &unit.catalogNumber, &unit.code)
		return unit, err
	})
	if err != nil {
		return false, err
	}
	// Lock units by ID like stock movements, then reserve counters by product.
	slices.SortStableFunc(units, func(left, right unitCode) int {
		return cmp.Compare(left.productID, right.productID)
	})

	var changedIDs []int64
	var changedCodes []string
	for first := 0; first < len(units); {
		catalogNumber := units[first].catalogNumber
		prefix := fmt.Sprintf("%s-%03d-", annex, catalogNumber)
		start := len(changedIDs)
		for first < len(units) && units[first].catalogNumber == catalogNumber {
			unit := units[first]
			tail, hasPrefix := strings.CutPrefix(unit.code, prefix)
			if !hasPrefix || !unitCodeSerialPattern.MatchString(tail) {
				changedIDs = append(changedIDs, unit.id)
			}
			first++
		}
		if count := len(changedIDs) - start; count > 0 {
			codes, err := newInventoryCodes(ctx, tx, annex, catalogNumber, count)
			if err != nil {
				return false, err
			}
			changedCodes = append(changedCodes, codes...)
		}
	}
	if len(changedIDs) > 0 {
		_, err = tx.Exec(ctx, `UPDATE inventory_units i SET code=c.code
			FROM unnest($1::bigint[],$2::text[]) AS c(id,code) WHERE i.id=c.id`, changedIDs, changedCodes)
	}
	return len(units) > 0, err
}

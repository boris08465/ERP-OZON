package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const receivingWarehouse = "Мой склад"

// Older receipts and imported stock link to a shipment through the stock document.
const shipmentReceiptUnits = `
	SELECT i.id, i.product_id, i.code, i.status, i.received_at, i.catalog_company_id
	FROM inventory_units i WHERE i.inbound_shipment_id=s.id AND i.company_id=s.company_id
	UNION ALL
	SELECT i.id, i.product_id, i.code, i.status, d.created_at, i.catalog_company_id
	FROM stock_documents d JOIN stock_movements m ON m.document_id=d.id
	JOIN inventory_units i ON i.id=m.unit_id AND i.company_id=d.company_id
	WHERE d.shipment_id=s.id AND d.company_id=s.company_id AND d.kind IN ('receive','opening')
		AND i.inbound_shipment_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM stock_movements correction WHERE correction.reverses_id=m.id)
`

func (a *app) receivingShipments(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT s.id,s.reference,s.annex_number,s.shipment_date,counts.*,
		EXISTS(SELECT 1 FROM stock_documents d WHERE d.shipment_id=s.id AND d.kind='opening') AS archived,
		EXISTS(SELECT 1 FROM inventory_units i WHERE i.inbound_shipment_id=s.id) AS scannable
		FROM inbound_shipments s
		CROSS JOIN LATERAL (
			SELECT count(*) FILTER (WHERE status='expected') AS expected_count,
				count(*) FILTER (WHERE status<>'expected') AS received_count
			FROM (`+shipmentReceiptUnits+`) units
		) counts
		WHERE s.company_id=$1
		ORDER BY (counts.expected_count=0),s.id DESC`, c)
}

func (a *app) initialStockDocuments(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT d.id,d.created_at,d.reason,w.name AS warehouse,counts.*
		FROM (
			SELECT id,created_at,destination_id,reason FROM stock_documents
			WHERE company_id=$1 AND kind='initial_stock' ORDER BY id DESC LIMIT 26 OFFSET $2
		) d JOIN warehouses w ON w.id=d.destination_id
		CROSS JOIN LATERAL (
			SELECT count(*) AS quantity, bool_or(correction.id IS NOT NULL) AS reversed
			FROM stock_movements m LEFT JOIN stock_movements correction ON correction.reverses_id=m.id
			WHERE m.document_id=d.id
		) counts ORDER BY d.id DESC`, c, positive(r.URL.Query().Get("offset")))
}

func (a *app) receivingDetail(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	object(w, r, a.db, `SELECT s.reference, $5::text AS warehouse, detail.*
	FROM inbound_shipments s CROSS JOIN LATERAL (
		WITH units AS (
			SELECT i.id, i.code, i.status, i.received_at, cp.name, p.sku
			FROM (`+shipmentReceiptUnits+`) i JOIN products p ON p.id=i.product_id
			JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
		)
		SELECT (SELECT count(*) FROM units WHERE status='expected') AS expected_count,
			(SELECT count(*) FROM units WHERE status<>'expected') AS received_count,
			coalesce((SELECT jsonb_agg(to_jsonb(page) ORDER BY page.id) FROM (
				SELECT id, code, name, sku FROM units WHERE status='expected' ORDER BY id LIMIT 50 OFFSET $3
			) page), '[]'::jsonb) AS expected,
			coalesce((SELECT jsonb_agg(to_jsonb(page) ORDER BY page.received_at DESC, page.id DESC) FROM (
				SELECT id, code, name, sku, received_at FROM units WHERE status<>'expected'
				ORDER BY received_at DESC, id DESC LIMIT 50 OFFSET $4
			) page), '[]'::jsonb) AS received
	) detail WHERE s.id=$1 AND s.company_id=$2`,
		pathID(r), c, positive(q.Get("expected_offset")), positive(q.Get("received_offset")), receivingWarehouse)
}

func (a *app) planShipmentUnits(w http.ResponseWriter, r *http.Request) {
	c, shipment := company(r), pathID(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !checkText(key, 100) {
		fail(w, bad("Требуется ключ идемпотентности"))
		return
	}
	var plan struct {
		ProductID int64
		Quantity  int
		Codes     []string
	}
	if err := read(w, r, &plan); err != nil {
		fail(w, err)
		return
	}
	if plan.ProductID < 1 || plan.Quantity < 1 || plan.Quantity > 50000 {
		fail(w, bad("Выберите товар и укажите количество от 1 до 50 000"))
		return
	}
	if len(plan.Codes) != 0 && len(plan.Codes) != plan.Quantity {
		fail(w, bad("Укажите по одному уникальному QR-коду на единицу товара"))
		return
	}
	seen := make(map[string]bool, len(plan.Codes))
	for i, code := range plan.Codes {
		code = strings.TrimSpace(code)
		if !checkText(code, 100) || strings.ContainsFunc(code, unicode.IsControl) || isERPUnitCode(code) {
			fail(w, bad("Введите внешний QR-код до 100 символов. Этот формат кодов назначает ERP"))
			return
		}
		if seen[code] {
			fail(w, bad("В списке есть повторяющиеся QR-коды"))
			return
		}
		seen[code] = true
		plan.Codes[i] = code
	}
	body, err := json.Marshal([]any{shipment, plan})
	if err != nil {
		fail(w, err)
		return
	}
	hash := sha256.Sum256(body)
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `INSERT INTO operation_requests (company_id, kind, request_key, request_hash)
		VALUES ($1, 'shipment_plan', $2, $3) ON CONFLICT DO NOTHING`, c, key, hash[:])
	if err != nil {
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		var previous []byte
		err = tx.QueryRow(ctx, `SELECT request_hash FROM operation_requests
			WHERE company_id=$1 AND kind='shipment_plan' AND request_key=$2`, c, key).Scan(&previous)
		if err != nil {
			fail(w, err)
			return
		}
		if !bytes.Equal(previous, hash[:]) {
			fail(w, conflict("Этот ключ уже использован для другого запроса"))
			return
		}
		reply(w, map[string]bool{"ok": true})
		return
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM inbound_shipments
		WHERE id=$1 AND company_id=$2 FOR UPDATE`, shipment, c).Scan(&shipment); err != nil {
		fail(w, err)
		return
	}
	var owner, catalogNumber int64
	var historical, productBarcode bool
	if err := tx.QueryRow(ctx, `SELECT c.catalog_company_id,
		EXISTS(SELECT 1 FROM stock_documents WHERE shipment_id=$1 AND kind='opening'),
		coalesce((SELECT catalog_number FROM company_products WHERE company_id=c.catalog_company_id AND product_id=$2),0),
		EXISTS(SELECT 1 FROM company_products WHERE company_id=c.catalog_company_id AND barcode=ANY($3))
		FROM companies c WHERE c.id=$4`, shipment, plan.ProductID, plan.Codes, c).
		Scan(&owner, &historical, &catalogNumber, &productBarcode); err != nil {
		fail(w, err)
		return
	}
	if historical {
		fail(w, conflict("Эта поставка уже отражена в складском учёте"))
		return
	}
	if catalogNumber == 0 {
		fail(w, missing)
		return
	}
	if productBarcode {
		fail(w, bad("Используйте индивидуальные QR-коды экземпляров"))
		return
	}
	codes := plan.Codes
	if len(codes) == 0 {
		annex, err := lockShipmentAnnex(ctx, tx, c, shipment)
		if err != nil {
			fail(w, err)
			return
		}
		codes, err = newInventoryCodes(ctx, tx, annex, catalogNumber, plan.Quantity)
		if err != nil {
			fail(w, err)
			return
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO inventory_units (company_id, product_id, status, inbound_shipment_id, code, catalog_company_id)
		SELECT $1, $2, 'expected', $3, code, $5
		FROM unnest($4::text[]) WITH ORDINALITY AS units(code, position) ORDER BY position`,
		c, plan.ProductID, shipment, codes, owner)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		fail(w, conflict("Один из QR-кодов уже зарегистрирован в ERP"))
		return
	}
	if err == nil {
		err = record(ctx, tx, c, actor(r).ID, "shipment_planned", map[string]any{
			"shipment_id": shipment, "product_id": plan.ProductID, "quantity": plan.Quantity,
		})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (a *app) receiveShipmentUnit(w http.ResponseWriter, r *http.Request) {
	c, shipment := company(r), pathID(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	var input struct{ Code string }
	if err := read(w, r, &input); err != nil {
		fail(w, err)
		return
	}
	code := strings.TrimSpace(input.Code)
	if !checkText(code, 100) || strings.ContainsFunc(code, unicode.IsControl) {
		fail(w, bad("Введите QR-код экземпляра"))
		return
	}
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	var u stockUnit
	var reference string
	err = tx.QueryRow(ctx, `SELECT i.id, i.code, i.status, i.version, s.reference
		FROM inventory_units i JOIN inbound_shipments s ON s.id=i.inbound_shipment_id
		JOIN inventory_unit_codes k ON k.unit_id=i.id AND k.company_id=i.company_id
		WHERE i.company_id=$1 AND i.inbound_shipment_id=$2 AND k.code=$3 FOR UPDATE OF i`, c, shipment, code).
		Scan(&u.id, &u.code, &u.status, &u.version, &reference)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, problem{404, "QR-код не входит в выбранную поставку"})
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	if u.status != "expected" {
		reply(w, map[string]any{"code": u.code, "already_received": true})
		return
	}

	var warehouse, document int64
	if err := tx.QueryRow(ctx, `SELECT id FROM warehouses WHERE name=$1`, receivingWarehouse).Scan(&warehouse); err != nil {
		fail(w, err)
		return
	}
	err = tx.QueryRow(ctx, `INSERT INTO stock_documents
		(company_id, actor_id, kind, destination_id, shipment_id, reason)
		VALUES ($1, $2, 'receive', $3, $4, $5) RETURNING id`,
		c, actor(r).ID, warehouse, shipment, "Приёмка по QR-коду · "+reference).Scan(&document)
	if err == nil {
		err = saveMovement(r, tx, document, u, warehouse, "available", 0)
	}
	if err == nil {
		err = record(ctx, tx, c, actor(r).ID, "stock_receive", map[string]int64{"document_id": document})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]any{"code": u.code, "already_received": false})
}

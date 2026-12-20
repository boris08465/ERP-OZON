package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const unitSelect = `SELECT i.id,i.code,i.serial,i.status,i.version,i.product_id,i.warehouse_id,p.sku,cp.name,w.name AS warehouse
 FROM inventory_units i JOIN products p ON p.id=i.product_id
 JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
 LEFT JOIN warehouses w ON w.id=i.warehouse_id`

func (a *app) unit(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, unitSelect+` WHERE i.company_id=$1 AND i.id=$2`, c, pathID(r))
}

func (a *app) units(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	object(w, r, a.db, unitSelect+` WHERE i.company_id=$1 AND ($2::bigint=0 OR i.warehouse_id=$2) AND ($3='' OR i.status=$3) AND ($4='' OR strpos(lower(cp.name||' '||p.sku||' '||i.code||' '||coalesce(i.serial,'')),lower($4))>0) ORDER BY i.id DESC LIMIT 100 OFFSET $5`, c, positive(q.Get("warehouse")), q.Get("status"), q.Get("q"), positive(q.Get("offset")))
}
func (a *app) scan(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if !checkText(code, 100) {
		fail(w, missing)
		return
	}
	var unitID int64
	err := a.db.QueryRow(r.Context(), `SELECT i.id FROM inventory_unit_codes k
		JOIN inventory_units i ON i.id=k.unit_id AND i.company_id=k.company_id
		WHERE k.company_id=$1 AND k.code=$2`, c, code).Scan(&unitID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, err)
		return
	}
	if err == nil {
		object(w, r, a.db, unitSelect+` WHERE i.company_id=$1 AND i.id=$2`, c, unitID)
		return
	}
	if isERPUnitCode(code) {
		fail(w, missing)
		return
	}
	object(w, r, a.db, `SELECT p.id,cp.name,p.sku,coalesce((SELECT jsonb_agg(to_jsonb(v)) FROM (`+unitSelect+`
 WHERE i.company_id=$1 AND i.product_id=p.id AND i.status='available' ORDER BY i.id LIMIT 100) v),'[]') AS units
 FROM companies c JOIN company_products cp ON cp.company_id=c.catalog_company_id
 JOIN products p ON p.id=cp.product_id WHERE c.id=$1 AND cp.barcode=$2`, c, code)
}
func (a *app) history(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT m.id,m.document_id,m.before_status,m.after_status,m.after_version,m.reverses_id,src.name AS source,dst.name AS destination,d.kind,d.reason,d.created_at,u.login
 FROM stock_movements m JOIN inventory_units i ON i.id=m.unit_id JOIN stock_documents d ON d.id=m.document_id
 JOIN users u ON u.id=d.actor_id LEFT JOIN warehouses src ON src.id=m.before_warehouse LEFT JOIN warehouses dst ON dst.id=m.after_warehouse
 WHERE i.company_id=$1 AND i.id=$2 ORDER BY m.id DESC`, c, pathID(r))
}
func (a *app) documents(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT d.id,d.kind,d.reason,d.created_at,d.shipment_id,u.login,(SELECT count(*) FROM stock_movements WHERE document_id=d.id) AS quantity FROM stock_documents d JOIN users u ON d.actor_id=u.id WHERE d.company_id=$1 ORDER BY d.id DESC LIMIT 100`, c)
}
func (a *app) balances(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT w.name AS warehouse,p.sku,cp.name,count(*) AS available
 FROM inventory_units i JOIN products p ON p.id=i.product_id
 JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
 JOIN warehouses w ON w.id=i.warehouse_id WHERE i.company_id=$1 AND i.status='available'
 GROUP BY w.id,p.id,cp.name ORDER BY w.name,p.sku`, c)
}

type unitInput struct {
	ID      int64
	Version int
}
type receiptLine struct {
	ProductID int64
	Quantity  int
	Serials   []string
}
type documentInput struct {
	SourceID, DestinationID, ShipmentID, ReversesDocumentID int64
	Reason                                                  string
	Units                                                   []unitInput
	Lines                                                   []receiptLine
}
type stockUnit struct {
	id, warehouse int64
	code, status  string
	version       int
}

func (a *app) postDocument(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	kind := chi.URLParam(r, "kind")
	switch kind {
	case "receive", "move", "writeoff", "correct", "initial_stock":
	default:
		fail(w, missing)
		return
	}
	if err := a.role(r, c, kind == "correct" || kind == "initial_stock"); err != nil {
		fail(w, err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !checkText(key, 100) {
		fail(w, bad("Требуется ключ идемпотентности"))
		return
	}
	var p documentInput
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if err := validateDocument(kind, p); err != nil {
		fail(w, err)
		return
	}
	id, err := a.applyDocument(r, c, kind, key, p)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": id})
}
func validateDocument(kind string, p documentInput) error {
	if (kind != "move" || strings.TrimSpace(p.Reason) != "") && !checkText(p.Reason, 1000) {
		return bad("Укажите основание операции")
	}
	if kind == "receive" || kind == "initial_stock" {
		limit := 500
		if kind == "initial_stock" {
			limit = 50000
			if p.ShipmentID != 0 {
				return bad("Для начальных остатков нужна только привязка к складу")
			}
		}
		if p.DestinationID < 1 || p.SourceID != 0 || p.ReversesDocumentID != 0 || len(p.Units) > 0 || len(p.Lines) == 0 || len(p.Lines) > 500 || p.ShipmentID < 0 {
			return bad("Укажите склад и состав приёмки")
		}
		total := 0
		for _, l := range p.Lines {
			if l.ProductID < 1 || l.Quantity < 1 || l.Quantity > limit || (len(l.Serials) != 0 && len(l.Serials) != l.Quantity) {
				return bad("Проверьте товар, количество и серийные номера")
			}
			total += l.Quantity
			for _, s := range l.Serials {
				if len([]rune(s)) > 120 {
					return bad("Серийный номер длиннее 120 символов")
				}
			}
		}
		if total > limit {
			return bad(fmt.Sprintf("До %d экземпляров на документ", limit))
		}
		return nil
	}
	if p.ShipmentID != 0 || len(p.Lines) > 0 {
		return bad("Некорректный состав документа")
	}
	if kind == "correct" {
		if p.ReversesDocumentID < 1 || p.SourceID != 0 || p.DestinationID != 0 || len(p.Units) > 0 {
			return bad("Укажите исходный документ")
		}
		return nil
	}
	if len(p.Units) == 0 || len(p.Units) > 500 || p.ReversesDocumentID != 0 {
		return bad("Выберите от 1 до 500 экземпляров")
	}
	if p.SourceID < 0 || (kind == "writeoff" && p.SourceID == 0) {
		return bad("Выберите исходный склад")
	}
	if (kind == "move" && (p.DestinationID < 1 || p.DestinationID == p.SourceID)) || (kind == "writeoff" && p.DestinationID != 0) {
		return bad("Проверьте склад назначения")
	}
	seen := map[int64]bool{}
	for _, u := range p.Units {
		if u.ID < 1 || u.Version < 1 || seen[u.ID] {
			return bad("Некорректный или повторяющийся экземпляр")
		}
		seen[u.ID] = true
	}
	return nil
}
func (a *app) applyDocument(r *http.Request, c int64, kind, key string, p documentInput) (int64, error) {
	ctx := r.Context()
	actorID := actor(r).ID
	data, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	hash := sha256.Sum256(data)
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO operation_requests(company_id,kind,request_key,request_hash) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, c, kind, key, hash[:])
	if err != nil {
		return 0, err
	}
	var id int64
	if tag.RowsAffected() == 0 {
		var old []byte
		err = tx.QueryRow(ctx, `SELECT request_hash,document_id FROM operation_requests WHERE company_id=$1 AND kind=$2 AND request_key=$3`, c, kind, key).Scan(&old, &id)
		if err != nil {
			return 0, err
		}
		if !bytes.Equal(old, hash[:]) {
			return 0, conflict("Этот ключ уже использован для другого запроса")
		}
		return id, nil
	}
	if kind == "move" || kind == "initial_stock" {
		var validDestination bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM warehouses WHERE id=$1 AND name<>$2)`,
			p.DestinationID, unlocatedWarehouse).Scan(&validDestination)
		if err != nil {
			return 0, err
		}
		if !validDestination {
			return 0, bad("Выберите действующий склад назначения")
		}
	}
	if p.ShipmentID != 0 {
		var shipmentID int64
		if err = tx.QueryRow(ctx, `SELECT id FROM inbound_shipments WHERE id=$1 AND company_id=$2 FOR UPDATE`, p.ShipmentID, c).Scan(&shipmentID); err != nil {
			return 0, err
		}
		var planned bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_units WHERE inbound_shipment_id=$1)`, shipmentID).Scan(&planned); err != nil {
			return 0, err
		}
		if planned {
			return 0, conflict("Принимайте товары этой поставки по QR-кодам")
		}
	}
	reason := strings.TrimSpace(p.Reason)
	if kind == "move" && reason == "" {
		reason = "Перемещение между складами"
	}
	err = tx.QueryRow(ctx, `INSERT INTO stock_documents(company_id,actor_id,kind,source_id,destination_id,shipment_id,reason) VALUES($1,$2,$3,nullif($4::bigint,0),nullif($5::bigint,0),nullif($6::bigint,0),$7) RETURNING id`, c, actorID, kind, p.SourceID, p.DestinationID, p.ShipmentID, reason).Scan(&id)
	if err != nil {
		return 0, err
	}
	if kind == "initial_stock" {
		if err = addInitialStock(r, tx, c, id, p); err != nil {
			return 0, err
		}
	} else if kind == "receive" {
		var owner int64
		if err := tx.QueryRow(ctx, `SELECT catalog_company_id FROM companies WHERE id=$1`, c).Scan(&owner); err != nil {
			return 0, err
		}
		var annex string
		if p.ShipmentID != 0 {
			annex, err = lockShipmentAnnex(ctx, tx, c, p.ShipmentID)
			if err != nil {
				return 0, err
			}
		}
		quantities := make(map[int64]int)
		for _, line := range p.Lines {
			quantities[line.ProductID] += line.Quantity
		}
		products := make([]int64, 0, len(quantities))
		for product := range quantities {
			products = append(products, product)
		}
		// Different receipts can share counters. Reserve them in the same order.
		sort.Slice(products, func(i, j int) bool { return products[i] < products[j] })
		nextNumber := make(map[int64]int64)
		catalogNumbers := make(map[int64]int64)
		for _, product := range products {
			var catalogNumber int64
			err = tx.QueryRow(ctx, `SELECT catalog_number FROM company_products WHERE company_id=$1 AND product_id=$2`, owner, product).Scan(&catalogNumber)
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, bad("Товар не входит в каталог выбранной компании")
			}
			if err != nil {
				return 0, err
			}
			if annex != "" {
				catalogNumbers[product] = catalogNumber
				nextNumber[product], err = reserveUnitNumbers(ctx, tx, annex, catalogNumber, quantities[product])
				if err != nil {
					return 0, err
				}
			}
		}
		for _, l := range p.Lines {
			for index := 0; index < l.Quantity; index++ {
				serial := ""
				if len(l.Serials) > 0 {
					serial = strings.TrimSpace(l.Serials[index])
				}
				code := ""
				if annex != "" {
					code = formatShipmentUnitCode(annex, catalogNumbers[l.ProductID], nextNumber[l.ProductID])
					nextNumber[l.ProductID]++
				}
				_, err = tx.Exec(ctx, `WITH new_unit AS (
     INSERT INTO inventory_units(company_id,product_id,warehouse_id,serial,catalog_company_id,code)
     VALUES($1,$2,$3,nullif($4,''),$6,coalesce(nullif($7,''),'U-' || lpad(nextval('inventory_code')::text,12,'0')))
     RETURNING id,warehouse_id,status,version
    ) INSERT INTO stock_movements(document_id,unit_id,after_warehouse,after_status,after_version)
    SELECT $5,id,warehouse_id,status,version FROM new_unit`,
					c, l.ProductID, p.DestinationID, serial, id, owner, code)
				if err != nil {
					return 0, err
				}
			}
		}
	} else if kind == "correct" {
		if err = a.reverseDocument(r, tx, c, id, p.ReversesDocumentID); err != nil {
			return 0, err
		}
	} else {
		sort.Slice(p.Units, func(i, j int) bool { return p.Units[i].ID < p.Units[j].ID })
		var source int64
		var multipleSources bool
		for _, input := range p.Units {
			var u stockUnit
			err = tx.QueryRow(ctx, `SELECT id,coalesce(warehouse_id,0),code,status,version FROM inventory_units WHERE company_id=$1 AND id=$2 FOR UPDATE`, c, input.ID).Scan(&u.id, &u.warehouse, &u.code, &u.status, &u.version)
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, missing
			}
			if err != nil {
				return 0, err
			}
			if u.version != input.Version {
				return 0, namedError(u.code, "версия изменилась, обновите карточку")
			}
			if u.status == "expected" {
				return 0, namedError(u.code, "товар в пути, сначала примите его по QR-коду")
			}
			if u.status != "available" {
				return 0, namedError(u.code, "экземпляр недоступен для этой операции")
			}
			if p.SourceID > 0 && u.warehouse != p.SourceID {
				return 0, namedError(u.code, "исходный склад не совпадает")
			}
			if kind == "move" && u.warehouse == p.DestinationID {
				return 0, namedError(u.code, "экземпляр уже на складе назначения")
			}
			destination, status := p.DestinationID, "available"
			if kind == "writeoff" {
				destination, status = u.warehouse, "written_off"
			}
			if source == 0 {
				source = u.warehouse
			}
			multipleSources = multipleSources || source != u.warehouse
			if err = saveMovement(r, tx, id, u, destination, status, 0); err != nil {
				return 0, err
			}
		}
		if kind == "move" && p.SourceID == 0 && !multipleSources {
			if _, err = tx.Exec(ctx, `UPDATE stock_documents SET source_id=$2 WHERE id=$1`, id, source); err != nil {
				return 0, err
			}
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE operation_requests SET document_id=$1 WHERE company_id=$2 AND kind=$3 AND request_key=$4`, id, c, kind, key); err != nil {
		return 0, err
	}
	if err = record(ctx, tx, c, actorID, "stock_"+kind, map[string]int64{"document_id": id}); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil { return 0, err }
	if kind == "writeoff" { securityEvent("stock_writeoff", actor(r).Login, c, id) }
	return id, nil
}
func addInitialStock(r *http.Request, tx pgx.Tx, company, document int64, input documentInput) error {
	ctx := r.Context()
	prefix := fmt.Sprintf("OST-%06d", document)
	for _, line := range input.Lines {
		var owner, catalogNumber int64
		err := tx.QueryRow(ctx, `SELECT c.catalog_company_id,p.catalog_number
			FROM companies c JOIN company_products p ON p.company_id=c.catalog_company_id
			WHERE c.id=$1 AND p.product_id=$2`, company, line.ProductID).Scan(&owner, &catalogNumber)
		if errors.Is(err, pgx.ErrNoRows) {
			return bad("Товар не входит в каталог выбранной компании")
		}
		if err != nil {
			return err
		}
		codes, err := newInventoryCodes(ctx, tx, prefix, catalogNumber, line.Quantity)
		if err != nil {
			return err
		}
		for i, serial := range line.Serials {
			line.Serials[i] = strings.TrimSpace(serial)
		}
		_, err = tx.Exec(ctx, `WITH new_units AS (
			INSERT INTO inventory_units(company_id,product_id,warehouse_id,catalog_company_id,serial,code)
			SELECT $1,$2,$3,$4,nullif(($5::text[])[n::int],''),code
			FROM unnest($7::text[]) WITH ORDINALITY AS units(code,n) ORDER BY n
			RETURNING id,warehouse_id,status,version
		) INSERT INTO stock_movements(document_id,unit_id,after_warehouse,after_status,after_version)
		SELECT $6,id,warehouse_id,status,version FROM new_units`,
			company, line.ProductID, input.DestinationID, owner, line.Serials, document, codes)
		if err != nil {
			return err
		}
	}
	return nil
}

func saveMovement(r *http.Request, tx pgx.Tx, doc int64, u stockUnit, destination int64, status string, reverses int64) error {
	_, err := tx.Exec(r.Context(), `WITH updated AS (
 UPDATE inventory_units SET warehouse_id=nullif($2::bigint,0),status=$3,version=version+1,
  received_at=CASE WHEN $3='expected' THEN NULL WHEN status='expected' THEN now() ELSE received_at END
 WHERE id=$1 RETURNING version
 ) INSERT INTO stock_movements(document_id,unit_id,before_warehouse,after_warehouse,before_status,after_status,after_version,reverses_id)
 SELECT $4,$1,nullif($5::bigint,0),nullif($2::bigint,0),$6,$3,version,nullif($7::bigint,0) FROM updated`, u.id, destination, status, doc, u.warehouse, u.status, reverses)
	return err
}
func (a *app) reverseDocument(r *http.Request, tx pgx.Tx, c, doc, original int64) error {
	ctx := r.Context()
	rows, err := tx.Query(ctx, `SELECT m.id,m.unit_id,
 CASE WHEN m.before_status='expected' THEN 0 ELSE coalesce(m.before_warehouse,m.after_warehouse) END,
 coalesce(m.before_status,'written_off'),coalesce(m.after_warehouse,0),m.after_status,m.after_version
 FROM stock_movements m JOIN stock_documents d ON d.id=m.document_id
 WHERE d.company_id=$1 AND d.id=$2 AND d.kind IN ('receive','move','writeoff','initial_stock') ORDER BY m.unit_id`, c, original)
	if err != nil {
		return err
	}
	type reversal struct {
		id, unit, beforeWarehouse, afterWarehouse int64
		before, after                             string
		version                                   int
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (reversal, error) {
		var v reversal
		err := row.Scan(&v.id, &v.unit, &v.beforeWarehouse, &v.before, &v.afterWarehouse, &v.after, &v.version)
		return v, err
	})
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return missing
	}
	for _, v := range items {
		var u stockUnit
		err = tx.QueryRow(ctx, `SELECT id,coalesce(warehouse_id,0),code,status,version FROM inventory_units WHERE company_id=$1 AND id=$2 FOR UPDATE`, c, v.unit).Scan(&u.id, &u.warehouse, &u.code, &u.status, &u.version)
		if err != nil {
			return err
		}
		if u.version != v.version || u.status != v.after || u.warehouse != v.afterWarehouse {
			return namedError(u.code, "есть последующее движение")
		}
		if err = saveMovement(r, tx, doc, u, v.beforeWarehouse, v.before, v.id); err != nil {
			return err
		}
	}
	return nil
}

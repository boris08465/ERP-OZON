package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const labelBatchSize = 500

// Imported and older receipts link their units through stock documents.
const labelShipmentUnits = `WITH linked AS (
	SELECT i.inbound_shipment_id AS shipment_id, i.id AS unit_id
	FROM inventory_units i
	WHERE i.company_id=$1 AND i.inbound_shipment_id IS NOT NULL
		AND ($2::bigint=0 OR i.inbound_shipment_id=$2)
		AND i.status IN ('expected','available')
	UNION
	SELECT d.shipment_id, m.unit_id
	FROM stock_documents d JOIN stock_movements m ON m.document_id=d.id
	JOIN inventory_units i ON i.id=m.unit_id AND i.company_id=d.company_id
	WHERE d.company_id=$1 AND d.shipment_id IS NOT NULL
		AND ($2::bigint=0 OR d.shipment_id=$2)
		AND d.kind IN ('opening','receive') AND i.status IN ('expected','available')
)`

func (a *app) labelShipments(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, labelShipmentUnits+`
		SELECT s.id, s.reference, count(*) AS quantity
		FROM linked JOIN inbound_shipments s ON s.id=linked.shipment_id
		WHERE s.company_id=$1 GROUP BY s.id ORDER BY s.id DESC`, c, int64(0))
}

func (a *app) labelShipmentProducts(w http.ResponseWriter, r *http.Request) {
	c, shipment := company(r), pathID(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	if shipment == 0 {
		fail(w, missing)
		return
	}
	object(w, r, a.db, labelShipmentUnits+`
		SELECT p.id, p.sku, cp.name, count(*) AS quantity FROM linked
		JOIN inventory_units i ON i.id=linked.unit_id JOIN products p ON p.id=i.product_id
		JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
		GROUP BY p.id,cp.name ORDER BY p.sku`, c, shipment)
}

type labelSelection struct {
	ShipmentID, ProductID, InitialStockDocumentID int64
	UnitIDs                                       []int64
	Offset, Count                                 int
	Template                                      string
}

func (s labelSelection) validate() error {
	if s.Template != "" && s.Template != "product_a4" && s.Template != "code128" {
		return bad("Выберите формат этикетки")
	}
	batch := len(s.UnitIDs) == 0 && s.Offset >= 0 && s.Count > 0 && s.Count <= labelBatchSize
	if batch && s.ShipmentID > 0 && s.InitialStockDocumentID == 0 && s.ProductID >= 0 {
		return nil
	}
	if batch && s.InitialStockDocumentID > 0 && s.ShipmentID == 0 && s.ProductID == 0 {
		return nil
	}
	if s.ShipmentID == 0 && s.InitialStockDocumentID == 0 && s.ProductID == 0 && s.Offset == 0 && s.Count == 0 &&
		len(s.UnitIDs) > 0 && len(s.UnitIDs) <= labelBatchSize {
		return nil
	}
	return bad("Выберите поставку, документ первичной приёмки или экземпляры для печати")
}

func (a *app) prepareLabels(ctx context.Context, c int64, selection labelSelection) ([]labelUnit, int, error) {
	tx, err := a.db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)

	version := qrLabelVersion
	switch selection.Template {
	case "product_a4":
		version = productA4LabelVersion
	case "code128":
		version = barcodeLabelVersion
	}
	version, err = labelVersion(ctx, tx, c, version)
	if err != nil {
		return nil, 0, err
	}

	var rows pgx.Rows
	quantity := len(selection.UnitIDs)
	if selection.InitialStockDocumentID > 0 {
		quantity = selection.Count
		rows, err = tx.Query(ctx, labelUnitSelect+`
			JOIN stock_movements m ON m.unit_id=i.id
			JOIN stock_documents d ON d.id=m.document_id AND d.company_id=i.company_id
			WHERE d.company_id=$1 AND d.id=$2 AND d.kind='initial_stock'
				AND NOT EXISTS (SELECT 1 FROM stock_movements correction WHERE correction.reverses_id=m.id)
			ORDER BY m.unit_id LIMIT $3 OFFSET $4`,
			c, selection.InitialStockDocumentID, selection.Count, selection.Offset)
	} else if selection.ShipmentID > 0 {
		quantity = selection.Count
		rows, err = tx.Query(ctx, labelShipmentUnits+"\n"+labelUnitSelect+`
			JOIN linked ON linked.unit_id=i.id
			WHERE ($3::bigint=0 OR p.id=$3)
			ORDER BY p.sku, i.id LIMIT $4 OFFSET $5`,
			c, selection.ShipmentID, selection.ProductID, selection.Count, selection.Offset)
	} else {
		rows, err = tx.Query(ctx, labelUnitSelect+`
			WHERE i.company_id=$1 AND i.id=ANY($2) ORDER BY array_position($2,i.id)`, c, selection.UnitIDs)
	}
	if err != nil {
		return nil, 0, err
	}
	units, err := collectLabelUnits(rows)
	if err != nil {
		return nil, 0, err
	}
	if len(units) != quantity {
		return nil, 0, conflict("Состав изменился. Обновите список и подготовьте PDF заново")
	}
	version = labelVersionForUnits(version, units)
	if err := loadLabelDetails(ctx, tx, c, version, units); err != nil {
		return nil, 0, err
	}
	return units, version, nil
}

func (a *app) previewLabels(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	var selection labelSelection
	if err := read(w, r, &selection); err != nil {
		fail(w, err)
		return
	}
	if err := selection.validate(); err != nil {
		fail(w, err)
		return
	}
	units, version, err := a.prepareLabels(r.Context(), c, selection)
	if err != nil {
		fail(w, err)
		return
	}
	pdf, err := renderLabels(units, version)
	if err != nil {
		fail(w, err)
		return
	}
	hash := sha256.Sum256(pdf)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Label-Hash", hex.EncodeToString(hash[:]))
	_, _ = w.Write(pdf)
}

func (a *app) recordLabelPrint(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	var p struct {
		labelSelection
		Hash string
	}
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if err := p.validate(); err != nil {
		fail(w, err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	hash, err := hex.DecodeString(p.Hash)
	if err != nil || len(hash) != sha256.Size || !checkText(key, 100) {
		fail(w, bad("Откройте PDF перед подтверждением печати"))
		return
	}
	ctx := r.Context()
	printSource := fmt.Sprintf("%d:%x", p.ShipmentID, hash)
	if p.InitialStockDocumentID > 0 {
		printSource = fmt.Sprintf("initial_stock:%d:%x", p.InitialStockDocumentID, hash)
	}
	printKey := sha256.Sum256([]byte(printSource))
	var id int64
	findJob := `SELECT id FROM label_jobs WHERE company_id=$1 AND print_key=$2`
	err = a.db.QueryRow(ctx, findJob, c, printKey[:]).Scan(&id)
	var snapshot, pdf []byte
	var version int
	var sku string
	if errors.Is(err, pgx.ErrNoRows) {
		var units []labelUnit
		units, version, err = a.prepareLabels(ctx, c, p.labelSelection)
		if err == nil {
			pdf, err = renderLabels(units, version)
		}
		if err == nil && sha256.Sum256(pdf) != [sha256.Size]byte(hash) {
			err = conflict("Данные этикеток изменились. Подготовьте PDF заново")
		}
		if err == nil {
			if p.ProductID > 0 {
				sku = units[0].SKU
			}
			snapshot, err = json.Marshal(units)
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		_, err = storeLabelPDF(ctx, tx, pdf)
		if err == nil {
			err = tx.QueryRow(ctx, `INSERT INTO label_jobs
				(company_id,actor_id,template_version,snapshot,file_hash,shipment_id,print_key,print_offset,selected_sku,initial_stock_document_id)
				VALUES($1,$2,$3,$4,$5,nullif($6::bigint,0),$7,$8,nullif($9,''),nullif($10::bigint,0))
				ON CONFLICT (company_id,print_key) DO NOTHING RETURNING id`,
				c, actor(r).ID, version, snapshot, hash, p.ShipmentID, printKey[:], p.Offset, sku, p.InitialStockDocumentID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				err = tx.QueryRow(ctx, findJob, c, printKey[:]).Scan(&id)
			}
		}
	}
	if err == nil {
		_, err = saveLabelConfirmation(ctx, tx, c, id, actor(r).ID, key)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": id})
}

func saveLabelConfirmation(ctx context.Context, tx pgx.Tx, c, job, user int64, key string) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO label_confirmations (job_id,actor_id,request_key)
		SELECT id,$3,nullif($4,'') FROM label_jobs WHERE company_id=$1 AND id=$2
		ON CONFLICT (job_id,actor_id,request_key) DO NOTHING RETURNING id`, c, job, user, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) && key != "" {
		err = tx.QueryRow(ctx, `SELECT lc.id FROM label_confirmations lc
			JOIN label_jobs j ON j.id=lc.job_id
			WHERE j.company_id=$1 AND lc.job_id=$2 AND lc.actor_id=$3 AND lc.request_key=$4`,
			c, job, user, key).Scan(&id)
		return id, err
	}
	if err != nil {
		return 0, err
	}
	return id, record(ctx, tx, c, user, "label_confirmed", map[string]int64{"id": id, "job_id": job})
}

func (a *app) labelPrintHistory(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT j.id, j.shipment_id,
		coalesce(s.reference,'Первичная приёмка № ' || j.initial_stock_document_id::text) AS reference,
		j.template_version, j.print_offset, j.selected_sku,
		CASE WHEN j.shipment_id IS NULL AND jsonb_array_length(j.snapshot)=1 THEN j.snapshot->0->>'Code' END AS unit_code,
		jsonb_array_length(j.snapshot) AS quantity, last.created_at AS printed_at, u.login,
		(SELECT count(*) FROM label_confirmations WHERE job_id=j.id) AS print_count
		FROM label_jobs j LEFT JOIN inbound_shipments s ON s.id=j.shipment_id
		JOIN LATERAL (
			SELECT id, actor_id, created_at FROM label_confirmations
			WHERE job_id=j.id ORDER BY id DESC LIMIT 1
		) last ON true
		JOIN users u ON u.id=last.actor_id
		WHERE j.company_id=$1 ORDER BY last.id DESC LIMIT 26 OFFSET $2`,
		c, positive(r.URL.Query().Get("offset")))
}

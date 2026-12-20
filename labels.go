package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/boombuler/barcode/code128"
	"github.com/boombuler/barcode/qr"
	"github.com/jackc/pgx/v5"
	"github.com/jung-kurt/gofpdf"
)

type labelUnit struct {
	ID              int64
	Code, Name, SKU string
	Serial          string `json:",omitempty"`
	ShipmentID      int64  `json:",omitempty"`
	ShipmentRef     string `json:",omitempty"`
	ShipmentAnnex   string `json:",omitempty"`
	Description     string `json:",omitempty"`
	Tariff          string `json:",omitempty"`
	Test            bool   `json:",omitempty"`
}

const (
	barcodeLabelVersion   = 1
	qrLabelVersion        = 2
	legacyA4LabelVersion  = 3
	productA4LabelVersion = 4
)

func (a *app) labelJobs(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT j.id,j.template_version,j.source_id,j.created_at,jsonb_array_length(j.snapshot) AS quantity,u.login,
 coalesce((SELECT jsonb_agg(jsonb_build_object('login',cu.login,'at',lc.created_at) ORDER BY lc.id DESC) FROM label_confirmations lc JOIN users cu ON cu.id=lc.actor_id WHERE lc.job_id=j.id),'[]') AS confirmations
 FROM label_jobs j JOIN users u ON u.id=j.actor_id WHERE j.company_id=$1 ORDER BY j.id DESC LIMIT 100`, c)
}
func (a *app) makeLabels(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	var p struct {
		UnitIDs              []int64
		DocumentID, SourceID int64
		Refresh, QR          bool
		Template             string
	}
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if len(p.UnitIDs) > 500 || p.DocumentID < 0 || p.SourceID < 0 ||
		(p.SourceID > 0 && (len(p.UnitIDs) > 0 || p.DocumentID > 0)) ||
		(p.DocumentID > 0 && len(p.UnitIDs) > 0) ||
		(p.SourceID == 0 && p.DocumentID == 0 && len(p.UnitIDs) == 0) ||
		(p.Refresh && p.SourceID == 0) || ((p.QR || p.Template != "") && p.SourceID > 0) {
		fail(w, bad("Выберите экземпляры, приёмку или задание печати"))
		return
	}
	if p.Template != "" && (p.Template != "product_a4" || p.QR) {
		fail(w, bad("Выберите один формат этикетки"))
		return
	}
	a.change(w, r, c, "label_generated", func(tx pgx.Tx) (int64, error) {
		ctx := r.Context()
		var snapshot, pdf []byte
		version := barcodeLabelVersion
		if p.QR {
			version = qrLabelVersion
		}
		if p.Template == "product_a4" {
			version = productA4LabelVersion
		}
		if p.SourceID > 0 {
			if err := tx.QueryRow(ctx, `SELECT j.snapshot,f.pdf,j.template_version
    FROM label_jobs j JOIN label_files f ON f.hash=j.file_hash
    WHERE j.company_id=$1 AND j.id=$2`, c, p.SourceID).Scan(&snapshot, &pdf, &version); err != nil {
				return 0, err
			}
			if p.Refresh {
				var old []labelUnit
				if err := json.Unmarshal(snapshot, &old); err != nil {
					return 0, err
				}
				for _, v := range old {
					p.UnitIDs = append(p.UnitIDs, v.ID)
				}
			}
		}
		if p.SourceID == 0 || p.Refresh {
			if version == legacyA4LabelVersion {
				version = productA4LabelVersion
			}
			var err error
			version, err = labelVersion(ctx, tx, c, version)
			if err != nil {
				return 0, err
			}
			var rows pgx.Rows
			if p.DocumentID > 0 {
				rows, err = tx.Query(ctx, labelUnitSelect+` WHERE i.company_id=$1 AND i.id IN (
     SELECT m.unit_id FROM stock_movements m JOIN stock_documents d ON d.id=m.document_id
     WHERE d.company_id=$1 AND d.id=$2 AND d.kind='receive'
    ) ORDER BY i.id`, c, p.DocumentID)
			} else {
				rows, err = tx.Query(ctx, labelUnitSelect+` WHERE i.company_id=$1 AND i.id=ANY($2) ORDER BY array_position($2,i.id)`, c, p.UnitIDs)
			}
			if err != nil {
				return 0, err
			}
			units, err := collectLabelUnits(rows)
			if err != nil {
				return 0, err
			}
			if len(units) == 0 || (p.DocumentID == 0 && len(units) != len(p.UnitIDs)) {
				return 0, missing
			}
			version = labelVersionForUnits(version, units)
			if err := loadLabelDetails(ctx, tx, c, version, units); err != nil {
				return 0, err
			}
			snapshot, err = json.Marshal(units)
			if err != nil {
				return 0, err
			}
			pdf, err = renderLabels(units, version)
			if err != nil {
				return 0, err
			}
		}
		hash, err := storeLabelPDF(ctx, tx, pdf)
		if err != nil {
			return 0, err
		}
		var id int64
		err = tx.QueryRow(ctx, `INSERT INTO label_jobs(company_id,actor_id,template_version,snapshot,file_hash,source_id) VALUES($1,$2,$3,$4,$5,nullif($6::bigint,0)) RETURNING id`, c, actor(r).ID, version, snapshot, hash, p.SourceID).Scan(&id)
		return id, err
	})
}

const labelUnitSelect = `SELECT i.id,i.code,cp.name,p.sku,coalesce(i.serial,''),coalesce(s.id,0),coalesce(s.reference,''),coalesce(s.annex_number,'')
 FROM inventory_units i JOIN products p ON p.id=i.product_id
 JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
 LEFT JOIN LATERAL (
  SELECT d.shipment_id
  FROM stock_movements m JOIN stock_documents d ON d.id=m.document_id
  WHERE i.inbound_shipment_id IS NULL AND m.unit_id=i.id AND d.company_id=i.company_id
    AND d.shipment_id IS NOT NULL AND d.kind IN ('opening','receive')
  ORDER BY m.id LIMIT 1
 ) origin ON true
 LEFT JOIN inbound_shipments s ON s.id=coalesce(i.inbound_shipment_id,origin.shipment_id) AND s.company_id=i.company_id`

func collectLabelUnits(rows pgx.Rows) ([]labelUnit, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (labelUnit, error) {
		var u labelUnit
		err := row.Scan(&u.ID, &u.Code, &u.Name, &u.SKU, &u.Serial, &u.ShipmentID, &u.ShipmentRef, &u.ShipmentAnnex)
		return u, err
	})
}

func labelVersion(ctx context.Context, tx pgx.Tx, companyID int64, version int) (int, error) {
	if version != barcodeLabelVersion && version != qrLabelVersion {
		return version, nil
	}
	var testStore bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM import_archives WHERE company_id=$1 AND store->>'kind'='test'
 )`, companyID).Scan(&testStore)
	if err != nil {
		return 0, err
	}
	if testStore {
		return productA4LabelVersion, nil
	}
	return version, nil
}

func labelVersionForUnits(version int, units []labelUnit) int {
	if version == barcodeLabelVersion {
		for _, unit := range units {
			if isShipmentUnitCode(unit.Code) {
				return qrLabelVersion
			}
		}
	}
	return version
}

func loadLabelDetails(ctx context.Context, tx pgx.Tx, companyID int64, version int, units []labelUnit) error {
	if version != productA4LabelVersion {
		return nil
	}
	skus := make([]string, len(units))
	for i := range units {
		skus[i] = units[i].SKU
	}
	var details map[string]struct {
		Description, Tariff string
		Test                bool
	}
	err := tx.QueryRow(ctx, `WITH archive AS (
  SELECT store->>'kind'='test' AS test, snapshot FROM import_archives WHERE company_id=$1
 ), imported AS (
  SELECT upper(btrim(item->>'sku')) AS sku, item
  FROM archive CROSS JOIN LATERAL jsonb_array_elements(snapshot->'catalog') AS item
 )
 SELECT coalesce(jsonb_object_agg(p.sku,jsonb_build_object(
  'description',coalesce(nullif(cp.description,''),i.item->>'description',''),
  'tariff',CASE WHEN i.item->>'notes' ~ '^ТН ВЭД: [0-9]{10}$' THEN i.item->>'notes' ELSE '' END,
  'test',coalesce((SELECT test FROM archive),false)
 )),'{}'::jsonb)
 FROM companies c JOIN company_products cp ON cp.company_id=c.catalog_company_id
 JOIN products p ON p.id=cp.product_id LEFT JOIN imported i ON i.sku=upper(btrim(p.sku))
 WHERE c.id=$1 AND p.sku=ANY($2)`, companyID, skus).Scan(&details)
	if err != nil {
		return err
	}
	for i := range units {
		detail := details[units[i].SKU]
		units[i].Description, units[i].Tariff, units[i].Test = detail.Description, detail.Tariff, detail.Test
	}
	return nil
}

func storeLabelPDF(ctx context.Context, tx pgx.Tx, pdf []byte) ([]byte, error) {
	hash := sha256.Sum256(pdf)
	_, err := tx.Exec(ctx, `INSERT INTO label_files(hash,pdf) VALUES($1,$2) ON CONFLICT (hash) DO NOTHING`, hash[:], pdf)
	return hash[:], err
}

func deterministicLabelPDF(pdf *gofpdf.Fpdf) {
	pdf.SetCatalogSort(true)
	pdf.SetCreationDate(time.Unix(0, 0).UTC())
	pdf.SetModificationDate(time.Unix(0, 0).UTC())
}

func renderLabels(units []labelUnit, version int) ([]byte, error) {
	if version == productA4LabelVersion {
		return renderA4Labels(units)
	}
	pdf := gofpdf.NewCustom(&gofpdf.InitType{UnitStr: "mm", Size: gofpdf.SizeType{Wd: 70, Ht: 40}, FontDirStr: "/usr/share/fonts/truetype/dejavu"})
	deterministicLabelPDF(pdf)
	pdf.SetMargins(4, 3, 4)
	pdf.SetAutoPageBreak(false, 0)
	pdf.AddUTF8Font("DejaVu", "", "DejaVuSans.ttf")
	if pdf.Err() {
		return nil, pdf.Error()
	}
	for _, u := range units {
		pdf.AddPage()
		if version == qrLabelVersion {
			if err := renderQRLabel(pdf, u); err != nil {
				return nil, err
			}
			continue
		}
		pdf.SetFont("DejaVu", "", 10)
		name := strings.Join(strings.Fields(u.Name), " ")
		lines := pdf.SplitText(name, 62)
		if len(lines) > 2 {
			return nil, bad(u.Code + " — название не помещается на этикетке")
		}
		pdf.SetXY(4, 3)
		for _, line := range lines {
			pdf.CellFormat(62, 4.7, line, "", 1, "L", false, 0, "")
		}
		pdf.SetFont("DejaVu", "", 9)
		if pdf.GetStringWidth(u.SKU) > 61 {
			return nil, bad(u.Code + " — SKU не помещается на этикетке")
		}
		pdf.SetXY(4, 13)
		pdf.Cell(62, 4, u.SKU)
		bar, err := code128.Encode(u.Code)
		if err != nil {
			return nil, err
		}
		width := bar.Bounds().Dx()
		// Two printer dots per module at 203 dpi.
		module := 2 * 25.4 / 203
		if float64(width+20)*module > 62 {
			return nil, bad(u.Code + " — штрихкод превышает ширину этикетки")
		}
		start := (70 - float64(width)*module) / 2
		for x := 0; x < width; {
			red, _, _, _ := bar.At(x, 0).RGBA()
			if red != 0 {
				x++
				continue
			}
			end := x + 1
			for end < width {
				red, _, _, _ = bar.At(end, 0).RGBA()
				if red != 0 {
					break
				}
				end++
			}
			pdf.Rect(start+float64(x)*module, 19, float64(end-x)*module, 13, "F")
			x = end
		}
		pdf.SetXY(4, 33)
		pdf.CellFormat(62, 4, u.Code, "", 0, "C", false, 0, "")
		drawShipmentCaption(pdf, u, 4, 37, 62, "C")
	}
	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func renderQRLabel(pdf *gofpdf.Fpdf, unit labelUnit) error {
	if err := drawLabelQR(pdf, unit.Code, 37.5, 2.7, 29); err != nil {
		return err
	}

	pdf.SetFont("DejaVu", "", 8)
	pdf.SetXY(4, 4)
	labelLines(pdf, strings.Join(strings.Fields(unit.Name), " "), 3)
	pdf.SetXY(4, 17)
	labelLines(pdf, unit.SKU, 2)
	if pdf.GetStringWidth(unit.Code) <= 60 {
		pdf.SetXY(4, 32.15)
		pdf.CellFormat(62, 3.8, unit.Code, "", 0, "L", false, 0, "")
	} else {
		pdf.SetXY(4, 25)
		pdf.SetFont("DejaVu", "", 7)
		labelLines(pdf, unit.Code, 3)
	}
	drawShipmentCaption(pdf, unit, 4, 36.6, 62, "L")
	return pdf.Error()
}

func drawShipmentCaption(pdf *gofpdf.Fpdf, unit labelUnit, x, y, width float64, align string) {
	if unit.ShipmentID == 0 {
		return
	}
	line := fmt.Sprintf("Поставка № %d", unit.ShipmentID)
	if unit.ShipmentAnnex != "" {
		line += " · " + unit.ShipmentAnnex
	} else if ref := strings.Join(strings.Fields(unit.ShipmentRef), " "); ref != "" {
		line += " · " + ref
	}
	pdf.SetFont("DejaVu", "", 6.5)
	if pdf.GetStringWidth(line) > width-2 {
		chars := []rune(line)
		for len(chars) > 0 && pdf.GetStringWidth(string(chars)+"…") > width-2 {
			chars = chars[:len(chars)-1]
		}
		line = strings.TrimRight(string(chars), " ") + "…"
	}
	pdf.SetXY(x, y)
	pdf.CellFormat(width, 2.65, line, "", 0, align, false, 0, "")
}

func drawLabelQR(pdf *gofpdf.Fpdf, code string, x, y, extent float64) error {
	matrix, err := qr.Encode(code, qr.M, qr.Auto)
	if err != nil {
		return err
	}
	size := matrix.Bounds().Dx()
	const dot = 25.4 / 203
	// Fit whole printer dots and reserve four clear modules on every side.
	module := math.Floor(extent/float64(size+8)/dot) * dot
	if module < 2*dot {
		return bad("QR-код слишком длинный для этикетки")
	}
	startX := x + (extent-float64(size)*module)/2
	startY := y + (extent-float64(size)*module)/2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			red, _, _, _ := matrix.At(x, y).RGBA()
			if red == 0 {
				pdf.Rect(startX+float64(x)*module, startY+float64(y)*module, module, module, "F")
			}
		}
	}

	return pdf.Error()
}

func labelLines(pdf *gofpdf.Fpdf, text string, limit int) {
	const width = 32
	lines := pdf.SplitText(text, width)
	if len(lines) > limit {
		lines = lines[:limit]
		lines[limit-1] += "…"
	}
	for _, line := range lines {
		pdf.SetX(4)
		pdf.CellFormat(width, 3.8, line, "", 1, "L", false, 0, "")
	}
}

func (a *app) labelPDF(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	id := pathID(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	var pdf []byte
	if err := a.db.QueryRow(r.Context(), `SELECT f.pdf FROM label_jobs j JOIN label_files f ON f.hash=j.file_hash
  WHERE j.company_id=$1 AND j.id=$2`, c, id).Scan(&pdf); err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=labels-%d.pdf", id))
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(pdf)
}
func (a *app) confirmLabel(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	id := pathID(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key != "" && !checkText(key, 100) {
		fail(w, bad("Некорректный ключ запроса"))
		return
	}
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	confirmation, err := saveLabelConfirmation(ctx, tx, c, id, actor(r).ID, key)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": confirmation})
}

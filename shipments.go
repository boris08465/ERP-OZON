package main

import (
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

var shipmentCostPattern = regexp.MustCompile(`^[0-9]{1,14}(\.[0-9]{1,2})?$`)
var shipmentRatePattern = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6})?$`)

func validAnnexNumber(number string) bool {
	return checkText(number, 40) && !strings.ContainsFunc(number, unicode.IsControl)
}

func validPayment(s string) bool {
	return s == "unpaid" || s == "planned" || s == "paid" || s == "unknown"
}

func shipmentDecimal(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
}

func shipmentCost(s string) (string, error) {
	cost := shipmentDecimal(s)
	if cost != "" && !shipmentCostPattern.MatchString(cost) {
		return "", bad("Укажите стоимость в юанях с точностью до двух знаков после запятой")
	}
	return cost, nil
}

func (a *app) shipments(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	goods, logistics := q.Get("goods"), q.Get("logistics")
	if (goods != "" && !validPayment(goods)) || (logistics != "" && !validPayment(logistics)) {
		fail(w, bad("Некорректный статус оплаты"))
		return
	}
	object(w, r, a.db, `SELECT s.id, s.reference, s.shipment_date, s.annex_number, s.annex_locked, s.goods_payment, s.logistics_payment,
		s.goods_cost_cny::text AS goods_cost_cny, s.logistics_cost_cny::text AS logistics_cost_cny,
		trim_scale(s.goods_exchange_rate)::text AS goods_exchange_rate,
		trim_scale(s.logistics_exchange_rate)::text AS logistics_exchange_rate,
		round(s.goods_cost_cny * s.goods_exchange_rate, 2)::text AS goods_paid_rub,
		round(s.logistics_cost_cny * s.logistics_exchange_rate, 2)::text AS logistics_paid_rub,
		NOT EXISTS (SELECT 1 FROM stock_documents d WHERE d.shipment_id=s.id AND d.kind='opening') AS can_plan,
		receipt.expected_count, receipt.received_count
		FROM inbound_shipments s
		CROSS JOIN LATERAL (
			SELECT count(*) FILTER (WHERE status='expected') AS expected_count,
				count(*) FILTER (WHERE status<>'expected') AS received_count
			FROM (`+shipmentReceiptUnits+`) units
		) receipt
		WHERE s.company_id=$1
			AND ($2='' OR s.goods_payment=$2 OR ($2='unpaid' AND s.goods_payment='unknown'))
			AND ($3='' OR s.logistics_payment=$3 OR ($3='unpaid' AND s.logistics_payment='unknown'))
		ORDER BY s.id DESC`, c, goods, logistics)
}

func (a *app) createShipment(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	var p struct {
		Reference, AnnexNumber, ShipmentDate, GoodsCostCNY, LogisticsCostCNY string
	}
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	annex := strings.TrimSpace(p.AnnexNumber)
	if annex != "" && !validAnnexNumber(annex) {
		fail(w, bad("Укажите номер приложения одной строкой до 40 символов"))
		return
	}
	reference := strings.TrimSpace(p.Reference)
	if reference == "" {
		reference = annex
	}
	if !checkText(reference, 150) {
		fail(w, bad("Укажите название поставки или номер приложения"))
		return
	}
	shipmentDate := strings.TrimSpace(p.ShipmentDate)
	if shipmentDate != "" {
		parsed, err := time.Parse(time.DateOnly, shipmentDate)
		if err != nil || parsed.Year() < 1 {
			fail(w, bad("Укажите дату поставки"))
			return
		}
	}
	goods, err := shipmentCost(p.GoodsCostCNY)
	if err != nil {
		fail(w, err)
		return
	}
	logistics, err := shipmentCost(p.LogisticsCostCNY)
	if err != nil {
		fail(w, err)
		return
	}
	a.change(w, r, c, "shipment_created", func(tx pgx.Tx) (int64, error) {
		var id int64
		err := tx.QueryRow(r.Context(), `INSERT INTO inbound_shipments
			(company_id, reference, goods_cost_cny, logistics_cost_cny, shipment_date, annex_number)
			VALUES ($1, $2, nullif($3,'')::numeric, nullif($4,'')::numeric, nullif($5,'')::date, nullif($6,'')) RETURNING id`,
			c, reference, goods, logistics, shipmentDate, annex).Scan(&id)
		return id, err
	})
}

func (a *app) updateShipmentAnnex(w http.ResponseWriter, r *http.Request) {
	c, id := company(r), pathID(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	var p struct{ AnnexNumber string }
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	annex := strings.TrimSpace(p.AnnexNumber)
	if !validAnnexNumber(annex) {
		fail(w, bad("Укажите номер приложения одной строкой до 40 символов"))
		return
	}
	a.change(w, r, c, "shipment_annex_updated", func(tx pgx.Tx) (int64, error) {
		ctx := r.Context()
		var current string
		var locked bool
		err := tx.QueryRow(ctx, `SELECT coalesce(annex_number,''),annex_locked FROM inbound_shipments
			WHERE id=$1 AND company_id=$2 FOR UPDATE`, id, c).Scan(&current, &locked)
		if err != nil {
			return 0, err
		}
		if locked && current != annex {
			return 0, conflict("Номер приложения уже используется в выданных QR-кодах")
		}
		hasUnits, err := refreshShipmentUnitCodes(ctx, tx, c, id, annex)
		if err != nil {
			return 0, err
		}
		_, err = tx.Exec(ctx, `UPDATE inbound_shipments SET annex_number=$3,annex_locked=annex_locked OR $4
			WHERE id=$1 AND company_id=$2`, id, c, annex, hasUnits)
		return id, err
	})
}

func (a *app) payment(w http.ResponseWriter, r *http.Request) {
	c, id := company(r), pathID(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	var p struct {
		Field, Status         string
		CostCNY, ExchangeRate *string
	}
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	var costColumn, rateColumn string
	switch p.Field {
	case "goods_payment":
		costColumn, rateColumn = "goods_cost_cny", "goods_exchange_rate"
	case "logistics_payment":
		costColumn, rateColumn = "logistics_cost_cny", "logistics_exchange_rate"
	default:
		fail(w, bad("Выберите оплату товара или логистики"))
		return
	}
	if !validPayment(p.Status) {
		fail(w, bad("Некорректный статус оплаты"))
		return
	}

	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)

	var oldStatus, oldCost, oldRate string
	err = tx.QueryRow(ctx, `SELECT `+p.Field+`, coalesce(`+costColumn+`::text,''),
		coalesce(trim_scale(`+rateColumn+`)::text,'')
		FROM inbound_shipments WHERE company_id=$1 AND id=$2 FOR UPDATE`, c, id).
		Scan(&oldStatus, &oldCost, &oldRate)
	if err != nil {
		fail(w, err)
		return
	}
	cost := oldCost
	if p.CostCNY != nil {
		cost, err = shipmentCost(*p.CostCNY)
		if err != nil {
			fail(w, err)
			return
		}
	}
	rate := ""
	if p.Status == "paid" {
		if cost == "" {
			fail(w, bad("Укажите стоимость в юанях перед оплатой"))
			return
		}
		rate = oldRate
		if p.ExchangeRate != nil {
			rate = shipmentDecimal(*p.ExchangeRate)
		}
		if !shipmentRatePattern.MatchString(rate) || strings.Trim(rate, "0.") == "" {
			fail(w, bad("Укажите курс оплаты в рублях за 1 юань. Курс должен быть больше нуля"))
			return
		}
	}

	tag, err := tx.Exec(ctx, `UPDATE inbound_shipments SET (`+p.Field+`,`+costColumn+`,`+rateColumn+`) =
		($3::text,nullif($4,'')::numeric,nullif($5,'')::numeric)
		WHERE company_id=$1 AND id=$2 AND (`+p.Field+`,`+costColumn+`,`+rateColumn+`)
		IS DISTINCT FROM ($3::text,nullif($4,'')::numeric,nullif($5,'')::numeric)`,
		c, id, p.Status, cost, rate)
	if err == nil && tag.RowsAffected() > 0 {
		err = record(ctx, tx, c, actor(r).ID, "payment_changed", map[string]any{
			"shipment_id": id, "field": p.Field, "old": oldStatus, "new": p.Status,
			"old_cost_cny": oldCost, "new_cost_cny": cost,
			"old_exchange_rate": oldRate, "new_exchange_rate": rate,
		})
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

package main

import "net/http"

func (a *app) movementHistory(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `WITH page AS (
		SELECT id, kind, created_at, actor_id, source_id, destination_id
		FROM stock_documents WHERE company_id=$1 AND kind IN ('move','imported_move')
		ORDER BY id DESC LIMIT 26 OFFSET $2
	)
	SELECT d.id, d.kind, d.created_at, u.login, src.name AS source, dst.name AS destination,
		details.quantity, details.reversed
	FROM page d JOIN users u ON u.id=d.actor_id
	LEFT JOIN warehouses src ON src.id=d.source_id
	LEFT JOIN warehouses dst ON dst.id=d.destination_id
	CROSS JOIN LATERAL (
		SELECT count(*) AS quantity,
			coalesce(bool_or(EXISTS(SELECT 1 FROM stock_movements c WHERE c.reverses_id=m.id)),false) AS reversed
		FROM stock_movements m WHERE m.document_id=d.id
	) details
	ORDER BY d.id DESC`, c, positive(r.URL.Query().Get("offset")))
}

func (a *app) movementDetails(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, false); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT m.id,i.code,cp.name,p.sku,src.name AS source,dst.name AS destination
	FROM stock_documents d JOIN stock_movements m ON m.document_id=d.id
	JOIN inventory_units i ON i.id=m.unit_id AND i.company_id=d.company_id
	JOIN products p ON p.id=i.product_id
	JOIN company_products cp ON cp.company_id=i.catalog_company_id AND cp.product_id=i.product_id
	LEFT JOIN warehouses src ON src.id=m.before_warehouse
	LEFT JOIN warehouses dst ON dst.id=m.after_warehouse
	WHERE d.company_id=$1 AND d.id=$2 AND d.kind IN ('move','imported_move')
	ORDER BY m.unit_id LIMIT 51 OFFSET $3`, c, pathID(r), positive(r.URL.Query().Get("offset")))
}

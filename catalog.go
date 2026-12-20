package main

import (
	"context"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	u := actor(r)
	object(w, r, a.db, `SELECT u.login,u.system_admin,coalesce((
  SELECT jsonb_agg(jsonb_build_object('id',c.id,'name',c.name,'role',m.role,
   'catalog_company_id',legal.id,'catalog_company_name',legal.name,
   'test_mode',coalesce(a.store->>'kind'='test',false)) ORDER BY c.name)
  FROM user_companies m JOIN companies c ON c.id=m.company_id
  JOIN companies legal ON legal.id=c.catalog_company_id
  LEFT JOIN import_archives a ON a.company_id=c.id WHERE m.user_id=u.id
 ),'[]') AS companies FROM users u WHERE u.id=$1`, u.ID)
}

const unlocatedWarehouse = "Склад не указан"

func (a *app) catalog(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	u := actor(r)
	if c == 0 {
		err := a.db.QueryRow(r.Context(), `SELECT coalesce((
   SELECT m.company_id FROM user_companies m JOIN companies c ON c.id=m.company_id
   WHERE m.user_id=$1 ORDER BY c.name LIMIT 1
  ),0)`, u.ID).Scan(&c)
		if err != nil {
			fail(w, err)
			return
		}
	}
	if c > 0 {
		if err := a.role(r, c, false); err != nil {
			fail(w, err)
			return
		}
	}
	object(w, r, a.db, `WITH ownership AS (
 SELECT catalog_company_id AS id FROM companies WHERE id=$1
 ), visible_stores AS (
 SELECT s.id,s.name FROM stores s JOIN ownership owner ON owner.id=s.company_id
 WHERE s.accounting_company_id=$1 OR EXISTS(
  SELECT 1 FROM user_companies m WHERE m.company_id=owner.id AND m.user_id=$4
 )
 ) SELECT
 coalesce((SELECT jsonb_agg(jsonb_build_object(
  'id',p.id,'sku',p.sku,'name',cp.name,'barcode',cp.barcode,'category_id',cp.category_id,'catalog_number',cp.catalog_number,
  'description',cp.description,'ozon_url',cp.ozon_url,'has_photo',cp.photo_jpeg IS NOT NULL,
  'store_ids',coalesce((SELECT jsonb_agg(sp.store_id ORDER BY sp.store_id)
   FROM store_products sp JOIN visible_stores s ON s.id=sp.store_id
   WHERE sp.company_id=cp.company_id AND sp.product_id=cp.product_id),'[]')
 ) ORDER BY cp.name,p.id) FROM company_products cp JOIN products p ON p.id=cp.product_id
 JOIN ownership owner ON owner.id=cp.company_id),'[]') AS products,
 coalesce((SELECT jsonb_agg(jsonb_build_object('id',c.id,'name',c.name) ORDER BY c.name)
  FROM categories c JOIN ownership owner ON owner.id=c.company_id),'[]') AS categories,
 coalesce((SELECT jsonb_agg(to_jsonb(s) ORDER BY s.name) FROM visible_stores s),'[]') AS stores,
 coalesce((SELECT jsonb_agg(jsonb_build_object('id',w.id,'name',w.name,'is_virtual',w.name=$3) ORDER BY w.name) FROM warehouses w),'[]') AS warehouses
 WHERE $1::bigint>0 OR $2::boolean`, c, u.System, unlocatedWarehouse, u.ID)
}

type productDetails struct {
	Description *string
	OzonURL     *string
	Photo       *string
}

func (details *productDetails) validate() ([]byte, error) {
	if details.Description != nil {
		description := strings.TrimSpace(*details.Description)
		if utf8.RuneCountInString(description) > 10000 {
			return nil, bad("Описание должно содержать до 10 000 символов")
		}
		details.Description = &description
	}
	if details.OzonURL != nil {
		link := strings.TrimSpace(*details.OzonURL)
		if link != "" {
			parsed, err := url.Parse(link)
			if err != nil || len(link) > 2048 || parsed.User != nil ||
				(parsed.Scheme != "https" && parsed.Scheme != "http") || !isOzonHost(parsed.Hostname()) {
				return nil, bad("Укажите ссылку на Ozon, начинающуюся с https:// или http://")
			}
		}
		details.OzonURL = &link
	}
	if details.Photo != nil && *details.Photo != "" {
		return decodeProductPhoto(*details.Photo)
	}
	return nil, nil
}

func isOzonHost(host string) bool {
	host = strings.ToLower(host)
	for _, domain := range []string{"ozon.ru", "ozon.com", "ozon.by", "ozon.kz"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (a *app) productPhoto(w http.ResponseWriter, r *http.Request) {
	companyID := company(r)
	if err := a.role(r, companyID, false); err != nil {
		fail(w, err)
		return
	}
	var data []byte
	err := a.db.QueryRow(r.Context(), `SELECT p.photo_jpeg
		FROM companies c JOIN company_products p ON p.company_id=c.catalog_company_id
		WHERE c.id=$1 AND p.product_id=$2 AND p.photo_jpeg IS NOT NULL`, companyID, pathID(r)).Scan(&data)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (a *app) requireCatalogAdmin(r *http.Request, companyID int64) (int64, error) {
	if companyID == 0 {
		return 0, bad("Выберите юрлицо")
	}
	if err := a.role(r, companyID, false); err != nil {
		return 0, err
	}
	var owner int64
	err := a.db.QueryRow(r.Context(), `SELECT catalog_company_id FROM companies WHERE id=$1`, companyID).Scan(&owner)
	if err != nil {
		return 0, err
	}
	return owner, a.role(r, owner, true)
}

func saveStoreAssignments(ctx context.Context, tx pgx.Tx, owner, product int64, stores []int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM store_products WHERE company_id=$1 AND product_id=$2`, owner, product); err != nil {
		return err
	}
	if len(stores) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO store_products(company_id,product_id,store_id)
 SELECT DISTINCT $1::bigint,$2::bigint,id FROM unnest($3::bigint[]) AS stores(id)`, owner, product, stores)
	return err
}
func (a *app) createCompany(w http.ResponseWriter, r *http.Request) {
	u := actor(r)
	if !u.System {
		fail(w, denied)
		return
	}
	var p struct{ Name string }
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if !checkText(p.Name, 120) {
		fail(w, bad("Укажите название компании"))
		return
	}
	a.change(w, r, 0, "company_created", func(tx pgx.Tx) (int64, error) {
		var id int64
		ctx := r.Context()
		if err := tx.QueryRow(ctx, `INSERT INTO companies(name) VALUES($1) RETURNING id`, strings.TrimSpace(p.Name)).Scan(&id); err != nil {
			return 0, err
		}
		_, err := tx.Exec(ctx, `INSERT INTO user_companies VALUES($1,$2,'admin')`, u.ID, id)
		if err != nil {
			return 0, err
		}
		return id, record(ctx, tx, id, u.ID, "company_created", map[string]string{"name": strings.TrimSpace(p.Name)})
	})
}
func (a *app) createCatalog(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "type")
	c := company(r)
	owner := c
	var err error
	switch kind {
	case "products", "categories", "stores":
		owner, err = a.requireCatalogAdmin(r, c)
	case "warehouses":
		if !actor(r).System || c != 0 {
			err = a.role(r, c, true)
		}
	default:
		err = missing
	}
	if err != nil {
		fail(w, err)
		return
	}
	var p struct {
		productDetails
		Name, SKU, Barcode string
		CategoryID         int64
		StoreIDs           []int64
	}
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if !checkText(p.Name, 120) {
		fail(w, bad("Укажите название (до 120 символов)"))
		return
	}
	photo, err := p.productDetails.validate()
	if err != nil {
		fail(w, err)
		return
	}
	a.change(w, r, owner, kind+"_created", func(tx pgx.Tx) (int64, error) {
		var id int64
		ctx := r.Context()
		name := strings.TrimSpace(p.Name)
		var err error
		switch kind {
		case "categories":
			err = tx.QueryRow(ctx, `INSERT INTO categories(company_id,name) VALUES($1,$2) RETURNING id`, owner, name).Scan(&id)
		case "stores":
			err = tx.QueryRow(ctx, `INSERT INTO stores(company_id,accounting_company_id,name) VALUES($1,$2,$3) RETURNING id`, owner, c, name).Scan(&id)
		case "warehouses":
			err = tx.QueryRow(ctx, `INSERT INTO warehouses(name) VALUES($1) RETURNING id`, name).Scan(&id)
		case "products":
			if !checkText(p.SKU, 28) || p.CategoryID < 0 || len(p.Barcode) > 80 {
				return 0, bad("Укажите артикул до 28 символов и проверьте категорию")
			}
			sku := strings.TrimSpace(p.SKU)
			err = tx.QueryRow(ctx, `INSERT INTO products(name,sku,category_id) VALUES($1,$2,nullif($3::bigint,0))
    ON CONFLICT(sku) DO NOTHING RETURNING id`, name, sku, p.CategoryID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				err = tx.QueryRow(ctx, `SELECT id FROM products WHERE sku=$1`, sku).Scan(&id)
			}
			if err != nil {
				return 0, err
			}
			_, err = tx.Exec(ctx, `INSERT INTO company_products
    (company_id,product_id,name,barcode,category_id,description,ozon_url,photo_jpeg)
    VALUES($1,$2,$3,nullif($4,''),nullif($5::bigint,0),coalesce($6,''),coalesce($7,''),$8)`,
				owner, id, name, strings.TrimSpace(p.Barcode), p.CategoryID, p.Description, p.OzonURL, photo)
			if err == nil && len(p.StoreIDs) > 0 {
				err = saveStoreAssignments(ctx, tx, owner, id, p.StoreIDs)
			}
		}
		return id, err
	})
}
func (a *app) users(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT u.id,u.login,m.role FROM users u JOIN user_companies m ON m.user_id=u.id WHERE m.company_id=$1 ORDER BY u.login`, c)
}
func (a *app) createUser(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	var p struct{ Login, Password, Role string }
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if !checkText(p.Login, 100) || !validRole(p.Role) {
		fail(w, bad("Укажите логин и роль"))
		return
	}
	hash, err := hashPassword(p.Password)
	if err != nil {
		fail(w, err)
		return
	}
	a.change(w, r, c, "user_created", func(tx pgx.Tx) (int64, error) {
		var id int64
		ctx := r.Context()
		if err := tx.QueryRow(ctx, `INSERT INTO users(login,password_hash) VALUES($1,$2) RETURNING id`, strings.ToLower(strings.TrimSpace(p.Login)), hash).Scan(&id); err != nil {
			return 0, err
		}
		_, err := tx.Exec(ctx, `INSERT INTO user_companies VALUES($1,$2,$3)`, id, c, p.Role)
		return id, err
	})
}
func validRole(role string) bool { return role == "admin" || role == "warehouse" }
func (a *app) membership(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	u := actor(r)
	if err := a.role(r, c, true); err != nil && !u.System {
		fail(w, err)
		return
	}
	var p struct{ Login, Role string }
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if !checkText(p.Login, 100) || !validRole(p.Role) {
		fail(w, bad("Укажите логин и роль"))
		return
	}
	a.change(w, r, c, "role_changed", func(tx pgx.Tx) (int64, error) {
		var id int64
		ctx := r.Context()
		query := `SELECT id FROM users WHERE login=$1`
		if !u.System {
			query += ` AND EXISTS(SELECT 1 FROM user_companies WHERE user_id=users.id AND company_id=$2)`
		}
		args := []any{strings.ToLower(strings.TrimSpace(p.Login))}
		if !u.System {
			args = append(args, c)
		}
		if err := tx.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			return 0, err
		}
		if id == u.ID && p.Role != "admin" {
			return 0, bad("Сохраните свою административную роль")
		}
		var old string
		err := tx.QueryRow(ctx, `SELECT role FROM user_companies WHERE user_id=$1 AND company_id=$2 FOR UPDATE`, id, c).Scan(&old)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO user_companies VALUES($1,$2,$3) ON CONFLICT(user_id,company_id) DO UPDATE SET role=excluded.role`, id, c, p.Role); err != nil {
			return 0, err
		}
		return id, record(ctx, tx, c, u.ID, "role_detail", map[string]any{"user_id": id, "old": old, "new": p.Role})
	})
}
func (a *app) auditList(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT l.id,l.action,l.detail,l.created_at,u.login FROM audit_logs l JOIN users u ON u.id=l.actor_id WHERE l.company_id=$1 ORDER BY l.id DESC LIMIT 200`, c)
}
func (a *app) updateProduct(w http.ResponseWriter, r *http.Request) {
	owner, err := a.requireCatalogAdmin(r, company(r))
	if err != nil {
		fail(w, err)
		return
	}
	var p struct {
		productDetails
		Name       *string
		CategoryID *int64
		StoreIDs   *[]int64
	}
	if err := read(w, r, &p); err != nil {
		fail(w, err)
		return
	}
	if p.Name != nil && !checkText(*p.Name, 120) {
		fail(w, bad("Укажите название до 120 символов"))
		return
	}
	if p.CategoryID != nil && *p.CategoryID < 0 {
		fail(w, bad("Выберите категорию товара"))
		return
	}
	hasDetails := p.Description != nil || p.OzonURL != nil || p.Photo != nil
	if p.Name == nil && p.CategoryID == nil && p.StoreIDs == nil && !hasDetails {
		fail(w, bad("Укажите изменения в карточке товара"))
		return
	}
	action := "product_renamed"
	photo, err := p.productDetails.validate()
	if err != nil {
		fail(w, err)
		return
	}
	if p.CategoryID != nil || p.StoreIDs != nil || hasDetails {
		action = "product_updated"
	}
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		p.Name = &name
	}
	a.change(w, r, owner, action, func(tx pgx.Tx) (int64, error) {
		ctx := r.Context()
		var id int64
		err := tx.QueryRow(ctx, `UPDATE company_products
   SET name=coalesce($3,name),category_id=nullif(coalesce($4,category_id),0),
       description=coalesce($5,description),ozon_url=coalesce($6,ozon_url),
       photo_jpeg=CASE WHEN $7 THEN $8::bytea ELSE photo_jpeg END
   WHERE company_id=$1 AND product_id=$2 RETURNING product_id`,
			owner, pathID(r), p.Name, p.CategoryID, p.Description, p.OzonURL, p.Photo != nil, photo).Scan(&id)
		if err == nil && p.StoreIDs != nil {
			err = saveStoreAssignments(ctx, tx, owner, id, *p.StoreIDs)
		}
		return id, err
	})
}

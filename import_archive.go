package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

func (a *app) importArchiveSummary(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	object(w, r, a.db, `SELECT store->>'name' AS name, store->>'kind' AS kind,
		jsonb_array_length(snapshot->'catalog') AS products,
		jsonb_array_length(snapshot->'lots') AS lots,
		jsonb_array_length(snapshot->'sales') AS sales,
		jsonb_array_length(snapshot->'fees') AS fees,
		jsonb_array_length(snapshot->'inventory'->'units') AS units
		FROM import_archives WHERE company_id=$1`, c)
}

func (a *app) importArchiveSection(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	section := chi.URLParam(r, "section")
	var data []byte
	var err error
	switch section {
	case "catalog":
		err = a.db.QueryRow(r.Context(), `SELECT coalesce((
			SELECT jsonb_agg(product - 'photo' || jsonb_build_object(
				'hasPhoto', photo.sku IS NOT NULL OR nullif(product->>'photo','') IS NOT NULL
			) ORDER BY position)
			FROM jsonb_array_elements(i.snapshot->'catalog') WITH ORDINALITY AS p(product, position)
			LEFT JOIN import_catalog_photos photo ON photo.company_id=i.company_id AND photo.sku=product->>'sku'
		), '[]'::jsonb) FROM import_archives i WHERE company_id=$1`, c).Scan(&data)
	case "lots", "sales", "fees":
		err = a.db.QueryRow(r.Context(), `SELECT snapshot->$2::text FROM import_archives WHERE company_id=$1`, c, section).Scan(&data)
	case "backup":
		err = a.db.QueryRow(r.Context(), `SELECT jsonb_set(i.snapshot,'{catalog}',coalesce((
			SELECT jsonb_agg(CASE WHEN photo.sku IS NULL THEN product ELSE product || jsonb_build_object(
				'photo','data:image/jpeg;base64,' || replace(encode(photo.jpeg,'base64'),chr(10),'')
			) END ORDER BY position)
			FROM jsonb_array_elements(i.snapshot->'catalog') WITH ORDINALITY AS p(product,position)
			LEFT JOIN import_catalog_photos photo ON photo.company_id=i.company_id AND photo.sku=product->>'sku'
		),'[]'::jsonb)) || jsonb_build_object('_store',i.store) FROM import_archives i WHERE i.company_id=$1`, c).Scan(&data)
	default:
		fail(w, missing)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	if section == "backup" {
		w.Header().Set("Content-Disposition", `attachment; filename="archive-backup.json"`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (a *app) importArchivePhoto(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	var data []byte
	var archived *string
	err := a.db.QueryRow(r.Context(), `SELECT photo.jpeg,product->>'photo'
		FROM import_archives i CROSS JOIN LATERAL jsonb_array_elements(i.snapshot->'catalog') AS p(product)
		LEFT JOIN import_catalog_photos photo ON photo.company_id=i.company_id AND photo.sku=product->>'sku'
		WHERE i.company_id=$1 AND product->>'sku'=$2`, c, chi.URLParam(r, "sku")).Scan(&data, &archived)
	if err != nil {
		fail(w, err)
		return
	}
	if data == nil {
		if archived == nil || *archived == "" {
			fail(w, pgx.ErrNoRows)
			return
		}
		encoded, ok := strings.CutPrefix(*archived, "data:image/jpeg;base64,")
		if !ok {
			fail(w, errors.New("invalid archive photo format"))
			return
		}
		data, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			fail(w, err)
			return
		}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (a *app) saveImportArchivePhoto(w http.ResponseWriter, r *http.Request) {
	c := company(r)
	if err := a.role(r, c, true); err != nil {
		fail(w, err)
		return
	}
	var input struct{ Photo string }
	if err := read(w, r, &input); err != nil {
		fail(w, err)
		return
	}
	data, err := decodeProductPhoto(input.Photo)
	if err != nil {
		fail(w, err)
		return
	}
	tag, err := a.db.Exec(r.Context(), `INSERT INTO import_catalog_photos (company_id,sku,jpeg)
		SELECT company_id,$2,$3 FROM import_archives
		WHERE company_id=$1 AND EXISTS(SELECT 1 FROM jsonb_array_elements(snapshot->'catalog') p WHERE p->>'sku'=$2)
		ON CONFLICT (company_id,sku) DO UPDATE SET jpeg=excluded.jpeg`, c, chi.URLParam(r, "sku"), data)
	if err != nil {
		fail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, missing)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func decodeProductPhoto(photo string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(photo)
	if err != nil || len(data) > 700<<10 {
		return nil, bad("Выберите изображение размером до 700 КБ после обработки")
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width > 1200 || size.Height > 1200 || size.Width < 1 || size.Height < 1 {
		return nil, bad("Не удалось прочитать фотографию")
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		return nil, bad("Не удалось прочитать фотографию")
	}
	return data, nil
}

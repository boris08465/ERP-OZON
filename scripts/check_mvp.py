"""Run against a local ERP instance. Creates isolated test companies and records."""
import concurrent.futures
import hashlib
import http.cookiejar
import json
import os
import secrets
import urllib.error
import urllib.request

BASE = os.environ.get("ERP_URL", "http://127.0.0.1:8080")
TAG = secrets.token_hex(5)


def client():
    return urllib.request.build_opener(
        urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())
    )


def call(opener, path, body=None, *, company=None, expected=200, method=None, key=None):
    if company is not None:
        path += ("&" if "?" in path else "?") + f"company={company}"
    headers = {"Content-Type": "application/json"} if body is not None else {}
    if key is not None:
        headers["Idempotency-Key"] = key
    request = urllib.request.Request(
        BASE + "/api" + path,
        data=json.dumps(body).encode() if body is not None else None,
        headers=headers,
        method=method,
    )
    try:
        response = opener.open(request, timeout=30)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        payload = response.read()
        result = payload if response.headers.get_content_type() == "application/pdf" else json.loads(payload)
        assert response.code == expected, (path, response.code, result)
        return result


admin = client()
call(admin, "/login", {"Login": os.environ.get("ERP_ADMIN_LOGIN", "admin"),
                       "Password": os.environ["ERP_ADMIN_PASSWORD"]})
a = call(admin, "/companies", {"Name": "Проверка А " + TAG})["id"]
b = call(admin, "/companies", {"Name": "Проверка Б " + TAG})["id"]
source = call(admin, "/catalog/warehouses", {"Name": "Склад № 1 " + TAG}, company=a)["id"]
target = call(admin, "/catalog/warehouses", {"Name": "Склад № 2 " + TAG}, company=a)["id"]
category = call(admin, "/catalog/categories", {"Name": "Категория " + TAG}, company=a)["id"]
other_category = call(admin, "/catalog/categories", {"Name": "Категория " + TAG}, company=b)["id"]
store = call(admin, "/catalog/stores", {"Name": "Магазин " + TAG}, company=a)["id"]
second_store = call(admin, "/catalog/stores", {"Name": "Магазин 2 " + TAG}, company=a)["id"]
other_store = call(admin, "/catalog/stores", {"Name": "Магазин " + TAG}, company=b)["id"]
product_spec = {"Name": "Тестовый генератор", "SKU": "TEST-" + TAG, "CategoryID": category,
                "Barcode": "BAR-A-" + TAG}
product = call(admin, "/catalog/products", {**product_spec, "StoreIDs": [store]}, company=a)["id"]
catalog_products = call(admin, "/catalog", company=a)[0]["products"]
assert [p["id"] for p in catalog_products] == [product]
catalog_number = catalog_products[0]["catalog_number"]
foreign_catalog = call(admin, "/catalog", company=b)[0]
assert foreign_catalog["products"] == []
assert [item["id"] for item in foreign_catalog["categories"]] == [other_category]
assert [item["id"] for item in foreign_catalog["stores"]] == [other_store]
call(admin, f"/products/{product}", {"Name": "Чужой товар"}, company=b, method="PATCH", expected=404)
call(admin, f"/products/{product}", {"CategoryID": other_category}, company=a, method="PATCH", expected=400)
call(admin, f"/products/{product}", {"StoreIDs": [other_store]}, company=a, method="PATCH", expected=400)
assert call(admin, "/catalog", company=a)[0]["products"][0]["store_ids"] == [store]
call(admin, f"/products/{product}", {"StoreIDs": [store, second_store]}, company=a, method="PATCH")
assert call(admin, "/catalog", company=a)[0]["products"][0]["store_ids"] == [store, second_store]
call(admin, f"/products/{product}", {"StoreIDs": []}, company=a, method="PATCH")
assert call(admin, "/catalog", company=a)[0]["products"][0]["store_ids"] == []
worker_password = secrets.token_urlsafe(24)
call(admin, "/users", {"Login": "worker-" + TAG, "Password": worker_password,
                       "Role": "warehouse"}, company=a)
worker = client()
call(worker, "/login", {"Login": "worker-" + TAG, "Password": worker_password})

shipment = call(admin, "/shipments", {"Reference": "TEST-" + TAG, "ShipmentDate": "2026-06-01", "AnnexNumber": "DOC-24/10",
                                    "GoodsCostCNY": "1250,50",
                                    "LogisticsCostCNY": "150.25"}, company=a)["id"]
shipment_path = f"/shipments/{shipment}"
draft = next(item for item in call(worker, "/receiving/shipments", company=a) if item["id"] == shipment)
assert draft["expected_count"] == 0 and draft["received_count"] == 0 and not draft["scannable"]
call(admin, shipment_path, {"Field": "goods_payment", "Status": "paid"},
     company=a, method="PATCH", expected=400)
call(admin, shipment_path, {"Field": "goods_payment", "Status": "paid", "ExchangeRate": "0"},
     company=a, method="PATCH", expected=400)
call(admin, shipment_path, {"Field": "goods_payment", "Status": "paid", "ExchangeRate": "12,34"},
     company=a, method="PATCH")
call(admin, shipment_path, {"Field": "logistics_payment", "Status": "planned", "CostCNY": "150,50"},
     company=a, method="PATCH")
receipt_body = {"DestinationID": source, "Reason": "Накладная",
                "Lines": [{"ProductID": product, "Quantity": 2}]}
receipt = call(worker, "/documents/receive", {**receipt_body, "ShipmentID": shipment},
               company=a, key="receipt")["id"]
call(admin, "/documents/receive", receipt_body, company=b, key="receipt", expected=400)
other_spec = {**product_spec, "Name": "Имя в компании Б", "Barcode": "BAR-B-" + TAG}
call(admin, "/catalog/products", other_spec, company=b, expected=400)
call(admin, "/catalog/products", {**other_spec, "CategoryID": other_category, "StoreIDs": [other_store]}, company=b)
foreign = call(admin, "/documents/receive", {**receipt_body, "Lines": [
    {"ProductID": product, "Quantity": 1}]}, company=b, key="receipt")["id"]
assert foreign != receipt
shipments = call(admin, "/shipments?goods=paid&logistics=planned", company=a)
assert [s["id"] for s in shipments] == [shipment]
assert shipments[0]["shipment_date"].startswith("2026-06-01")
assert shipments[0]["received_count"] == 2 and shipments[0]["expected_count"] == 0
listed = next(item for item in call(worker, "/receiving/shipments", company=a) if item["id"] == shipment)
assert listed["received_count"] == 2 and not listed["scannable"]
assert call(worker, f"/receiving/shipments/{shipment}", company=a)[0]["received_count"] == 2
assert len([r for r in call(admin, "/audit", company=a) if r["action"] == "payment_changed"]) == 2
assert shipments[0]["goods_cost_cny"] == "1250.50" and shipments[0]["goods_exchange_rate"] == "12.34"
assert shipments[0]["goods_paid_rub"] == "15431.17"
assert shipments[0]["logistics_cost_cny"] == "150.50" and shipments[0]["logistics_exchange_rate"] is None
call(admin, shipment_path, {"Field": "logistics_payment", "Status": "paid", "ExchangeRate": "12.8"},
     company=a, method="PATCH")
shipment_paid = call(admin, "/shipments?goods=paid&logistics=paid", company=a)[0]
assert shipment_paid["goods_paid_rub"] == "15431.17"
assert shipment_paid["logistics_paid_rub"] == "1926.40" and shipment_paid["logistics_exchange_rate"] == "12.8"
call(admin, shipment_path, {"Field": "logistics_payment", "Status": "unpaid"}, company=a, method="PATCH")
shipment_unpaid = call(admin, "/shipments?goods=paid&logistics=unpaid", company=a)[0]
assert shipment_unpaid["logistics_cost_cny"] == "150.50" and shipment_unpaid["logistics_paid_rub"] is None
assert shipment_unpaid["logistics_exchange_rate"] is None
call(admin, shipment_path, {"Field": "logistics_payment", "Status": "paid"},
     company=a, method="PATCH", expected=400)

units = call(worker, "/units", company=a)
assert {unit["code"] for unit in units} == {f"DOC-24/10-{catalog_number:03d}-{serial}" for serial in ("AA001", "AA002")}
one, two = units
other = call(admin, "/units", company=b)[0]
assert call(worker, f"/units/{one['id']}", company=a) == [one]
assert call(worker, f"/units/{other['id']}", company=a) == []
assert call(worker, "/scan?code=" + one["code"], company=a)[0]["id"] == one["id"]
assert call(worker, "/scan?code=" + other["code"], company=a, expected=404) == call(
    worker, "/scan?code=U-unknown", company=a, expected=404)
call(worker, "/units", company=b, expected=403)
call(worker, "/catalog", company=b, expected=403)
assert call(worker, "/scan?code=BAR-A-" + TAG, company=a)[0]["id"] == product
assert call(admin, "/scan?code=BAR-A-" + TAG, company=b) == []
call(worker, "/labels", {"UnitIDs": [one["id"], other["id"]]}, company=a, expected=404)
foreign_job = call(admin, "/labels", {"UnitIDs": [other["id"]]}, company=b)["id"]
call(worker, f"/labels/{foreign_job}/pdf", company=b, expected=403)
job = call(worker, "/labels", {"DocumentID": receipt}, company=a)["id"]
pdf = call(worker, f"/labels/{job}/pdf", company=a)
assert pdf.startswith(b"%PDF")
a4_pdf = call(worker, "/labels/preview", {"UnitIDs": [one["id"]], "Template": "product_a4"}, company=a)
assert a4_pdf.startswith(b"%PDF") and a4_pdf != pdf
call(worker, f"/labels/{job}/confirm", {}, company=a)
call(admin, f"/products/{product}", {"Name": "Тестовый генератор обновлённый"},
     company=a, method="PATCH")
assert call(admin, f"/units/{other['id']}", company=b)[0]["name"] == "Имя в компании Б"
new_category = call(admin, "/catalog/categories", {"Name": "Тип товара " + TAG}, company=a)["id"]
call(admin, f"/products/{product}", {"CategoryID": new_category}, company=a, method="PATCH")
reclassified = call(admin, "/catalog", company=a)[0]["products"][0]
assert reclassified["category_id"] == new_category and reclassified["name"] == "Тестовый генератор обновлённый"
assert call(admin, "/catalog", company=b)[0]["products"][0]["category_id"] == other_category
assert call(admin, "/catalog", company=b)[0]["products"][0]["catalog_number"] != catalog_number
copy = call(worker, "/labels", {"SourceID": job}, company=a)["id"]
assert call(worker, f"/labels/{copy}/pdf", company=a) == pdf
refreshed = call(worker, "/labels", {"SourceID": job, "Refresh": True}, company=a)["id"]
assert call(worker, f"/labels/{refreshed}/pdf", company=a) != pdf


def counts():
    return {r["warehouse"]: r["available"] for r in call(worker, "/balances", company=a)}


def item(unit, version=None):
    return {"ID": unit["id"], "Version": unit["version"] if version is None else version}


assert counts() == {"Склад № 1 " + TAG: 2}
call(worker, "/documents/writeoff", {"SourceID": source, "Reason": "Брак", "Units": [item(two)]},
     company=a, key="writeoff")
movement = {"SourceID": source, "DestinationID": target, "Reason": "Перемещение",
            "Units": [item(one)]}
call(worker, "/documents/move", {**movement, "Units": [item(one), item(two, 2)]},
     company=a, key="invalid", expected=409)
assert counts() == {"Склад № 1 " + TAG: 1}
history = f"/units/{one['id']}/history"
assert len(call(worker, history, company=a)) == 1


def move(key):
    try:
        return call(worker, "/documents/move", movement, company=a, key=key)["id"]
    except AssertionError as error:
        assert error.args[0][1] == 409, error
        return None


with concurrent.futures.ThreadPoolExecutor(2) as pool:
    proposals = dict(zip(("move-a", "move-b"), pool.map(move, ("move-a", "move-b"))))
winners = [(k, v) for k, v in proposals.items() if v is not None]
assert len(winners) == 1, proposals
winning_key, document = winners[0]
assert call(worker, "/documents/move", movement, company=a, key=winning_key)["id"] == document
call(worker, "/documents/move", {**movement, "Reason": "Другое основание"},
     company=a, key=winning_key, expected=409)
assert counts() == {"Склад № 2 " + TAG: 1}
assert len(call(worker, history, company=a)) == 2
call(admin, "/documents/correct", {"ReversesDocumentID": document, "Reason": "Исправление"},
     company=a, key="reverse")
assert counts() == {"Склад № 1 " + TAG: 1}
print(f"Проверки API пройдены. Тестовые компании: {a}, {b}.")

# Scan receiving uses a separate shipment plan and the QR code as the unit identity.
planned_shipment = call(admin, "/shipments", {"Reference": "QR-" + TAG, "ShipmentDate": "2026-10-19"}, company=a)["id"]
receipt_path = f"/receiving/shipments/{planned_shipment}"
annex_path = f"/shipments/{planned_shipment}/annex"
code_prefix = f"DOC-20260601-{catalog_number:03d}-"
plan = {"ProductID": product, "Quantity": 1}
call(admin, receipt_path + "/plan", plan, company=a, key="plan-generated", expected=400)
call(admin, annex_path, {"AnnexNumber": "DOC-20260601"}, company=b, method="PATCH", expected=404)
call(admin, annex_path, {"AnnexNumber": "DOC-20260601"}, company=a, method="PATCH")
call(admin, receipt_path + "/plan", plan, company=a, key="plan-generated")
call(admin, receipt_path + "/plan", plan, company=a, key="plan-generated")
call(admin, annex_path, {"AnnexNumber": "DOC-20260602"}, company=a, method="PATCH", expected=409)
external_qr = "BOX:" + TAG
call(admin, receipt_path + "/plan", {**plan, "Codes": [external_qr]}, company=a, key="plan-external")


def receipt_detail():
    return call(worker, receipt_path, company=a)[0]


detail = receipt_detail()
assert detail["warehouse"] == "Мой склад"
assert detail["expected_count"] == 2 and detail["received_count"] == 0
assert counts() == {"Склад № 1 " + TAG: 1}
qr_units = detail["expected"]
assert qr_units[0]["code"] == code_prefix + "AA001" and qr_units[1]["code"] == external_qr
transit_units = call(worker, "/units?status=expected", company=a)
assert {u["id"] for u in transit_units} == {u["id"] for u in qr_units}
assert all(u["warehouse_id"] is None and u["warehouse"] is None for u in transit_units)
call(worker, "/documents/move", {"DestinationID": target, "Units": [item(transit_units[0])]},
     company=a, key="move-in-transit", expected=409)

qr_job = call(admin, "/labels", {"UnitIDs": [u["id"] for u in qr_units], "QR": True}, company=a)["id"]
qr_pdf = call(admin, f"/labels/{qr_job}/pdf", company=a)
assert qr_pdf.startswith(b"%PDF")
call(worker, receipt_path + "/scan", {"Code": "UNKNOWN"}, company=a, expected=404)
call(worker, "/documents/receive", {**receipt_body, "ShipmentID": planned_shipment},
     company=a, key="manual-while-planned", expected=409)


def receive_generated(_):
    return call(worker, receipt_path + "/scan", {"Code": qr_units[0]["code"]}, company=a)


with concurrent.futures.ThreadPoolExecutor(2) as pool:
    replies = list(pool.map(receive_generated, range(2)))
assert sorted(reply["already_received"] for reply in replies) == [False, True]
detail = receipt_detail()
assert [u["code"] for u in detail["expected"]] == [external_qr]
assert [u["code"] for u in detail["received"]] == [qr_units[0]["code"]]
assert counts()["Мой склад"] == 1

movement = call(worker, f"/units/{qr_units[0]['id']}/history", company=a)[0]
call(admin, "/documents/correct", {"ReversesDocumentID": movement["document_id"], "Reason": "Ошибочный скан"},
     company=a, key="reverse-scan")
assert receipt_detail()["expected_count"] == 2 and "Мой склад" not in counts()
restored_transit = call(worker, "/scan?code=" + qr_units[0]["code"], company=a)[0]
assert restored_transit["status"] == "expected" and restored_transit["warehouse_id"] is None
correction = call(worker, f"/units/{restored_transit['id']}/history", company=a)[0]
assert correction["kind"] == "correct" and correction["destination"] is None
for unit in qr_units:
    call(worker, receipt_path + "/scan", {"Code": unit["code"]}, company=a)
detail = receipt_detail()
assert detail["expected_count"] == 0 and detail["received_count"] == 2
assert counts()["Мой склад"] == 2
print("Проверены приёмка по QR, повторный скан, корректировка и остатки.")

# Destination-only moves derive each source from current stock inside the transaction.
def planned_units():
    planned_ids = {u["id"] for u in qr_units}
    return [u for u in call(worker, "/units?status=available", company=a) if u["id"] in planned_ids]


first = planned_units()[0]
virtual_warehouse = next((w for w in call(worker, "/catalog")[0]["warehouses"] if w["is_virtual"]), None)
if virtual_warehouse:
    call(worker, "/documents/move", {"DestinationID": virtual_warehouse["id"], "Units": [item(first)]},
         company=a, key="invalid-destination", expected=400)
call(worker, "/documents/move", {"DestinationID": first["warehouse_id"], "Units": [item(first)]},
     company=a, key="same-warehouse", expected=409)
separate = call(worker, "/documents/move", {"DestinationID": source, "Units": [item(first)]},
                company=a, key="separate")["id"]
before_move = {u["id"]: u["warehouse_id"] for u in planned_units()}
batch = {"DestinationID": target, "Units": [item(u) for u in planned_units()]}
batch_id = call(worker, "/documents/move", batch, company=a, key="mixed")["id"]
assert call(worker, "/documents/move", batch, company=a, key="mixed")["id"] == batch_id
assert all(u["warehouse_id"] == target for u in planned_units())

movement_log = "/movement-history"
latest, previous, *_ = call(worker, movement_log, company=a)
assert latest["id"] == batch_id and latest["quantity"] == 2 and latest["source"] is None
assert previous["id"] == separate and previous["source"] == "Мой склад"
batch_units = f"{movement_log}/{batch_id}/units"
assert {u["source"] for u in call(worker, batch_units, company=a)} == {"Мой склад", "Склад № 1 " + TAG}
assert call(admin, batch_units, company=b) == []
call(admin, "/documents/correct", {"ReversesDocumentID": batch_id, "Reason": "Проверка отмены"},
     company=a, key="reverse-mixed")
assert {u["id"]: u["warehouse_id"] for u in planned_units()} == before_move
assert call(worker, movement_log, company=a)[0]["reversed"]
print("Проверены статус «В пути», перемещение из разных складов и история перемещений.")

# Concurrent additions share an annex and product counter. Retrying a batch keeps its codes.
def add_shipment_batch(index):
    return call(admin, receipt_path + "/plan", {**plan, "Quantity": 2}, company=a, key=f"batch-{index}")


with concurrent.futures.ThreadPoolExecutor(2) as pool:
    list(pool.map(add_shipment_batch, range(2)))
add_shipment_batch(0)
assert {unit["code"] for unit in receipt_detail()["expected"]} == {
    f"{code_prefix}AA{index:03d}" for index in range(2, 6)
}
same_annex = call(admin, "/shipments", {"Reference": "QR-2-" + TAG, "ShipmentDate": "2026-10-20",
                                      "AnnexNumber": "DOC-20260601"}, company=a)["id"]
same_annex_path = f"/receiving/shipments/{same_annex}"
call(admin, same_annex_path + "/plan", {**plan, "Quantity": 996}, company=a, key="next-ship")
same_annex_first = call(admin, same_annex_path, company=a)[0]
assert same_annex_first["expected"][0]["code"] == code_prefix + "AA006"
same_annex_last = call(admin, same_annex_path + "?expected_offset=993", company=a)[0]
assert [u["code"] for u in same_annex_last["expected"]] == [
    code_prefix + "AA999", code_prefix + "AA000", code_prefix + "AB001"
]
call(worker, receipt_path + "/scan", {"Code": code_prefix + "AB001"}, company=a, expected=404)
print("Проверены номера приложений в QR, общий счётчик для одного приложения и переход с AA на AB.")

previous_unit = call(worker, "/scan?code=" + external_qr, company=a)[0]
call(admin, annex_path, {"AnnexNumber": "DOC-20260601"}, company=a, method="PATCH")
renewed_unit = call(worker, "/scan?code=" + external_qr, company=a)[0]
assert renewed_unit["id"] == previous_unit["id"] and renewed_unit["code"] == code_prefix + "AB002"
assert renewed_unit["status"] == previous_unit["status"] and renewed_unit["version"] == previous_unit["version"]
assert call(worker, receipt_path + "/scan", {"Code": external_qr}, company=a)["already_received"]
assert call(worker, "/scan?code=" + renewed_unit["code"], company=a)[0] == renewed_unit
call(admin, same_annex_path + "/plan", {**plan, "Codes": [external_qr]}, company=a, key="reuse-old", expected=409)
call(admin, annex_path, {"AnnexNumber": "DOC-20260601"}, company=a, method="PATCH")
assert call(worker, "/scan?code=" + external_qr, company=a)[0] == renewed_unit

before = counts()
opening = {"DestinationID": target, "Reason": "Начальные остатки",
           "Lines": [{"ProductID": product, "Quantity": 2, "Serials": ["OLD-A", "OLD-B"]}]}
call(worker, "/documents/initial_stock", opening, company=a, key="opening", expected=403)
call(admin, "/documents/initial_stock", {**opening, "ShipmentID": planned_shipment},
     company=a, key="opening", expected=400)
call(admin, "/documents/initial_stock", {**opening, "Lines": opening["Lines"] + [{"ProductID": 999999999, "Quantity": 1}]},
     company=a, key="opening", expected=400)
assert counts() == before
opening_id = call(admin, "/documents/initial_stock", opening, company=a, key="opening")["id"]
assert call(admin, "/documents/initial_stock", opening, company=a, key="opening")["id"] == opening_id
assert counts()["Склад № 2 " + TAG] == before.get("Склад № 2 " + TAG, 0) + 2
assert call(admin, "/receiving/initial-stock", company=a)[0]["quantity"] == 2
assert call(worker, "/units?q=OLD-A", company=a)[0]["code"] == f"OST-{opening_id:06d}-{catalog_number:03d}-AA001"
opening_labels = {"InitialStockDocumentID": opening_id, "Offset": 0, "Count": 2}
opening_pdf = call(admin, "/labels/preview", opening_labels, company=a)
assert opening_pdf.startswith(b"%PDF")
call(admin, "/labels/preview", opening_labels, company=b, expected=409)
call(admin, "/labels/printed", {**opening_labels, "Hash": hashlib.sha256(opening_pdf).hexdigest()},
     company=a, key="opening-print")
assert call(admin, "/labels/history", company=a)[0]["reference"] == f"Первичная приёмка № {opening_id}"
call(admin, "/documents/correct", {"ReversesDocumentID": opening_id, "Reason": "Проверка отмены"},
     company=a, key="reverse-opening")
assert counts() == before
assert call(admin, "/receiving/initial-stock", company=a)[0]["reversed"]
call(admin, "/labels/preview", opening_labels, company=a, expected=409)
print("Проверены все поставки в приёмке, ввод остатков, этикетки и отмена документа.")

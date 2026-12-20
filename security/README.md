# Анализ событий и подготовка черновика инцидента ERP

Учебные компоненты индивидуального проекта «Складская ERP»: ДЗ №1 — потоковый анализатор, ДЗ №2 — агент разбора результатов. Отчёт использует администратор ERP: он проверяет учётную запись и документы списания. Агент сохраняет черновик для этой проверки; изменения складских остатков выполняются штатными средствами ERP.

## Среда и запуск

Linux, Go **1.25 или новее**, Git, Python 3, GCC и `/usr/bin/wc`. Проверено на «Альт Рабочая станция» 11.1, 4 vCPU, 8 ГиБ RAM. Модуль `warehouse-erp/security` использует стандартную библиотеку Go. Базовый backend ERP сохраняет собственный `go.mod` и версию Go 1.23.

На «Альт» от root:

```sh
apt-get update
apt-get install -y golang gcc git python3
```

Обычный пользователь:

```sh
git clone -b homework/security-automation https://github.com/boris08465/ERP-OZON.git ~/ERP-OZON-homework
cd ~/ERP-OZON-homework/security
mkdir -p bin
go build -o bin/erp-security ./cmd/erp-security
go test -race -count=1 -v ./...
go vet ./...
python3 scripts/verify.py
python3 scripts/benchmark.py
```

`verify.py` создаёт синтетические события и записанные ответы модели, прогоняет проверки и сохраняет результаты в `artifacts/run-…`. Ссылка `artifacts/latest` указывает на последний успешный прогон. Демонстрация работает локально, без ключей внешней модели, PostgreSQL и Docker. Реплеи воспроизводят запросы инструментов; новый провайдер подключается реализацией интерфейса `Provider`.

## ДЗ №1

```sh
bin/erp-security analyze \
  --input artifacts/latest/data/events.jsonl \
  --root artifacts/latest/data \
  --workers 4 --queue 32 --output /tmp/erp-report.json
cat artifacts/latest/data/events.jsonl | bin/erp-security analyze \
  --input - --root artifacts/latest/data --output /tmp/erp-stdin-report.json
bin/erp-security diagnose --root artifacts/latest/data --path artifact.txt
```

В `model.go` определена схема события. Два правила: три неудачных входа и последующее списание в пределах пяти минут; повторное списание тем же пользователем в той же компании в пределах пяти минут. Источники `erp_auth` и `erp_audit` различаются, общий ключ — нормализованный логин. Каждое срабатывание содержит конкретные идентификаторы исходных событий.

```mermaid
flowchart LR
  A[Файл или stdin JSONL] --> B[Ограниченный reader]
  B --> C[Очередь jobs]
  C --> D[W исполнителей]
  D --> E[Порядок входа]
  E --> F[Время событий и watermark]
  F --> G[Два правила]
  G --> H[JSON-отчёт с evidence]
```

## ДЗ №2

```sh
mkdir -p artifacts/manual-drafts
bin/erp-security agent \
  --data-root artifacts/latest/data \
  --draft-root artifacts/manual-drafts \
  --replay artifacts/latest/data/replays/success.json \
  --run-id manual-01 --actor user --timeout 1m \
  --audit artifacts/manual-01-audit.jsonl \
  --output artifacts/manual-01-result.json
```

Приложение показывает запуск, субъекта, инструмент, конкретные параметры и их digest. Ввод `yes` подтверждает только эту операцию. `no` или конец ввода оставляет черновик без изменений. Для нового показа используется новый `run-id` и новый файл аудита; повтор прежней операции демонстрирует идемпотентность.

Инструменты: `read_report` через локальный MCP, `read_artifact` и `write_draft`. Формальные схемы:

```sh
bin/erp-security schemas
bin/erp-security eval --data-root artifacts/latest/data --output /tmp/gate.json
bin/erp-security eval --data-root artifacts/latest/data \
  --mutate-expectation --output /tmp/gate-failure.json
echo "exit=$?"
```

Последняя команда намеренно меняет контрольное ожидание: gate получает `pass=false`, код процесса — 1. Обычная оценка должна завершиться кодом 0. Протокол MCP — JSON-RPC 2.0, stdio, версия `2024-11-05`: `initialize`, `notifications/initialized`, `tools/list`, `tools/call`. Сервер предоставляет только `read_report` и самостоятельно проверяет границы файлов.

## Связь со складской ERP

`security_events.go` добавляет необязательный JSONL-журнал. `SECURITY_EVENTS_FILE` выбирает оператор. В журнал попадают неудачные входы из `auth.go` и новые успешно проведённые списания из `stock.go`. Пароли, cookie, токены и тела запросов туда не записываются. Повтор идемпотентного складского запроса возвращает прежний документ до участка регистрации нового списания.

Для Compose задайте в `.env`:

```dotenv
SECURITY_EVENTS_FILE=/tmp/erp-security-events.jsonl
```

После обычного запуска ERP выгрузите журнал:

```sh
docker compose exec -T app cat /tmp/erp-security-events.jsonl > security-events.jsonl
```

Исторические списания из транзакционного `audit_logs` экспортируются отдельно:

```sh
psql "$DATABASE_URL" -v company=1 -Atf security/sql/export_audit.sql > writeoffs.jsonl
```

Выбирается одна компания. Для анализа используется один поток `erp_audit` — живой журнал либо SQL-выгрузка — вместе с `erp_auth`. Параметр `artifact` в событиях задаёт относительный путь внутри отдельной области учебных файлов.

## Материалы сдачи

- [Исследование анализатора](docs/DZ1.md), [замеры](docs/measurements.md).
- [Описание агента и проверки](docs/DZ2.md).
- [Команды для скриншотов](docs/SCREENSHOTS.md).
- [Сохранённые результаты проверок](results/README.md), включая исходные события, записанные ответы и фактический черновик.
- `artifacts/latest/verification.json`, `gate.json`, `gate-failure.json`, `audit-*.jsonl`, `agent-*.json`, `tool-schemas.json`.
- `artifacts/benchmark/measurements.json`: исходные времена и peak RSS каждого процесса.

Коды завершения: 0 — завершённый запуск; 1 — провал обязательной оценки `eval`; 2 — неверный синтаксис команды; 3 — ошибка исполнения или частичный анализ. Отказ отдельному инструменту может завершить агентный диалог кодом 0: фактический отказ отражается в `denied`, аудите и состоянии файлов. В `eval` проверяются все три вида свидетельств.

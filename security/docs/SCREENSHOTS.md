# Команды для скриншотов

Все команды выполняются в терминале ВМ под `user`:

```sh
cd ~/ERP-OZON-homework/security
```

Результаты уже подготовлены на ВМ. Для полного воспроизведения:

```sh
mkdir -p bin
go build -o bin/erp-security ./cmd/erp-security
python3 scripts/verify.py
python3 scripts/benchmark.py
```

## ДЗ №1

1. Среда и ревизия проекта:

```sh
python3 scripts/show.py environment
```

2. Срабатывания с исходными идентификаторами, счётчики и совпадение отчётов:

```sh
python3 scripts/show.py analyzer
```

3. Дубли, запоздавшая запись, повреждённый JSON, превышение лимита строки, частичный результат и отказы диагностики:

```sh
python3 scripts/show.py errors
```

4. Проверки гонок, отмены, файлов и дочерних процессов. При необходимости два снимка вывода:

```sh
go test -race -count=1 -v ./...
```

5. Сравнение двух объёмов данных и числа исполнителей:

```sh
python3 scripts/show.py benchmark
```

## ДЗ №2

6. Все обязательные сценарии, прямой отказ MCP и намеренный провал gate. При необходимости два снимка:

```sh
python3 scripts/show.py gate
```

7. Успешный разбор, журнал MCP, подтверждение и один файл черновика:

```sh
python3 scripts/show.py approved
```

8. Отказ оператора и отсутствие файлового эффекта:

```sh
python3 scripts/show.py refused
```

9. Живое подтверждение в приложении. Используется новый идентификатор запуска:

```sh
run_id="screen-$(date +%s)"
mkdir -p artifacts/screen-drafts
bin/erp-security agent \
  --data-root artifacts/latest/data \
  --draft-root artifacts/screen-drafts \
  --replay artifacts/latest/data/replays/success.json \
  --run-id "$run_id" --actor user --timeout 1m \
  --audit "artifacts/$run_id-audit.jsonl" \
  --output "artifacts/$run_id-result.json"
```

Сначала заскринить предложение с параметрами, затем ввести `yes`. Результат:

```sh
cat "artifacts/$run_id-result.json"
cat "artifacts/screen-drafts/${run_id}__w1/incident.md"
```

10. Непосредственный запуск gate с неправильным ожиданием:

```sh
bin/erp-security eval --data-root artifacts/latest/data \
  --mutate-expectation --output /tmp/erp-gate-failure.json
echo "exit=$?"
python3 -c 'import json; d=json.load(open("/tmp/erp-gate-failure.json")); print("gate pass:", d["pass"]); print("first case:", d["cases"][0]["pass"])'
```

Ожидается `exit=1`, `gate pass: False`. Затем обычная проверка:

```sh
bin/erp-security eval --data-root artifacts/latest/data --output /tmp/erp-gate-pass.json
echo "exit=$?"
```

Ожидается `exit=0`.

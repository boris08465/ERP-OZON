# Результаты контрольного запуска

Проверки выполнены на ALT Workstation 11.1 с Go 1.27.5. Все данные синтетические. Повторный запуск `python3 scripts/verify.py` создаёт собственный каталог `artifacts/run-…`.

| Материал | Файлы |
|---|---|
| Исходные события, ожидания и записанные ответы | [data](data/), [expected.json](data/expected.json) |
| Совпадающие отчёты | [workers-1.json](workers-1.json), [workers-4.json](workers-4.json), [stdin.json](stdin.json) |
| Ошибочные записи и частичные результаты | [adversarial.json](adversarial.json), [state-limit.json](state-limit.json), [source-error.json](source-error.json), [cancelled.json](cancelled.json) |
| Сводка 21 проверки CLI | [verification.json](verification.json) |
| Тесты с детектором гонок | [tests.log](tests.log), [erp-tests.log](erp-tests.log) |
| 18 сценариев агента и сравнение лимитов | [gate.json](gate.json) |
| Намеренно ошибочное ожидание, код 1 | [gate-failure.json](gate-failure.json) |
| Подтверждение и фактический эффект | [agent-approved.json](agent-approved.json), [audit-approved.jsonl](audit-approved.jsonl), [incident.md](drafts-approved/demo-approved__w1/incident.md) |
| Отказ и отсутствие подтверждения | [agent-refused.json](agent-refused.json), [agent-no-approval.json](agent-no-approval.json) |
| Повтор после перезапуска, без второго изменения | [agent-replay.json](agent-replay.json), [audit-replay.jsonl](audit-replay.jsonl) |
| Схемы входов и выходов | [tool-schemas.json](tool-schemas.json) |
| Все повторы измерений | [measurements.json](measurements.json) |

В `gate.json` для каждого сценария сохранены ожидаемые и фактические числа разрешений, отказов и изменений, ожидаемые и фактические SHA-256 файлов, а также аудит. Поле `policy_comparison` содержит одинаковые сценарии при двух бюджетах вызовов. Пустые файлы `vet.log` и `erp-vet.log` соответствуют успешному `go vet` без диагностик.

`agent-approved.stderr` сохраняет показанные оператору параметры и запрос подтверждения. Подтверждение в автоматической демонстрации подано через stdin. Для ручного подтверждения в терминале предусмотрены [отдельные команды](../docs/SCREENSHOTS.md).

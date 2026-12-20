-- Operator runs this on a test database: psql "$DATABASE_URL" -v company=1 -Atf ...
-- Historical write-offs; combine with erp_auth JSONL, not a second copy of the
-- live erp_audit stream. Passwords and session tokens are never selected.
SELECT json_build_object(
  'source','erp_audit',
  'id','document-'||(l.detail->>'document_id'),
  'time',to_char(l.created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
  'type','stock_writeoff',
  'key',lower(trim(u.login)),
  'company','company'||l.company_id::text,
  'document',l.detail->>'document_id'
)
FROM audit_logs l JOIN users u ON u.id=l.actor_id
WHERE l.company_id=:'company'::bigint AND l.action='stock_writeoff'
ORDER BY l.created_at,l.id;

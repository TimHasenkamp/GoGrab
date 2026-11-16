-- +goose Up
-- +goose StatementBegin

-- Earlier builds inserted an operator row at signup/begin, before any
-- authenticator was bound. Such "unclaimed" rows could be taken over by
-- anyone who started a signup for the same username. Signup now creates the
-- operator and its first credential atomically at finish, so these rows are
-- dead weight. Rows that own requests (e.g. GOGRAB_DEV_USER) are kept.
DELETE FROM operators o
WHERE NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.operator_id = o.id)
  AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.operator_id = o.id);

-- +goose StatementEnd

-- +goose Down
-- Deleted rows had no credentials and no requests; nothing to restore.
SELECT 1;

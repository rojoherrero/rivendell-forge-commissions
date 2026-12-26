-- name: InsertCommission :exec
INSERT INTO commissions (
    id, patron_id, title, description, item_category, priority, status,
    assigned_smith_id, reservation_id, reservation_key, reservation_attempt,
    reservation_status, reservation_expires_at, quoted_amount, quoted_currency,
    quoted_at, approved_by, approved_at, started_at, completed_at, cancelled_at,
    cancellation_reason, completion_notes, created_by, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10, $11,
    $12, $13, $14, $15,
    $16, $17, $18, $19, $20, $21,
    $22, $23, $24, $25, $26
);

-- name: UpdateCommission :execrows
UPDATE commissions
SET
    status = $2,
    assigned_smith_id = $3,
    reservation_id = $4,
    reservation_key = $5,
    reservation_attempt = $6,
    reservation_status = $7,
    reservation_expires_at = $8,
    quoted_amount = $9,
    quoted_currency = $10,
    quoted_at = $11,
    approved_by = $12,
    approved_at = $13,
    started_at = $14,
    completed_at = $15,
    cancelled_at = $16,
    cancellation_reason = $17,
    completion_notes = $18,
    updated_at = $19
WHERE id = $1;

-- name: GetCommissionByID :one
SELECT * FROM commissions WHERE id = $1;

-- name: GetCommissionByIDForUpdate :one
SELECT * FROM commissions WHERE id = $1 FOR UPDATE;

-- name: GetCommissionByReservationID :one
SELECT * FROM commissions WHERE reservation_id = $1;

-- name: GetCommissionByReservationIDForUpdate :one
SELECT * FROM commissions WHERE reservation_id = $1 FOR UPDATE;

-- name: ListCommissions :many
SELECT * FROM commissions
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('assigned_smith_id')::uuid IS NULL OR assigned_smith_id = sqlc.narg('assigned_smith_id'))
  AND (sqlc.narg('patron_id')::uuid IS NULL OR patron_id = sqlc.narg('patron_id'))
  AND (sqlc.narg('item_category')::text IS NULL OR item_category = sqlc.narg('item_category'))
  AND (sqlc.narg('priority')::text IS NULL OR priority = sqlc.narg('priority'))
ORDER BY created_at DESC, id DESC
LIMIT $1 OFFSET $2;

-- name: CountCommissions :one
SELECT COUNT(*) FROM commissions
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('assigned_smith_id')::uuid IS NULL OR assigned_smith_id = sqlc.narg('assigned_smith_id'))
  AND (sqlc.narg('patron_id')::uuid IS NULL OR patron_id = sqlc.narg('patron_id'))
  AND (sqlc.narg('item_category')::text IS NULL OR item_category = sqlc.narg('item_category'))
  AND (sqlc.narg('priority')::text IS NULL OR priority = sqlc.narg('priority'));

-- name: DeleteCommissionMaterials :exec
DELETE FROM commission_materials WHERE commission_id = $1;

-- name: InsertCommissionMaterial :exec
INSERT INTO commission_materials (commission_id, material_id, quantity)
VALUES ($1, $2, $3);

-- name: ListCommissionMaterials :many
SELECT commission_id, material_id, quantity
FROM commission_materials
WHERE commission_id = $1
ORDER BY material_id;

-- name: ListCommissionMaterialsByCommissionIDs :many
SELECT commission_id, material_id, quantity
FROM commission_materials
WHERE commission_id = ANY($1::uuid[])
ORDER BY commission_id, material_id;

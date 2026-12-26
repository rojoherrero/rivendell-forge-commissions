-- name: UpsertSmithOnboarded :exec
INSERT INTO smith_projections (
    identity_id, display_name, rank, availability, specialties, bio, active, updated_at
) VALUES (
    $1, $2, $3, $4, $5, '', TRUE, $6
)
ON CONFLICT (identity_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    rank = EXCLUDED.rank,
    availability = EXCLUDED.availability,
    active = TRUE,
    updated_at = EXCLUDED.updated_at;

-- name: UpsertSmithProfile :exec
INSERT INTO smith_projections (
    identity_id, display_name, rank, availability, specialties, bio, active, updated_at
) VALUES (
    $1, $2, $3, 'available', $4, $5, TRUE, $6
)
ON CONFLICT (identity_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    rank = EXCLUDED.rank,
    specialties = EXCLUDED.specialties,
    bio = EXCLUDED.bio,
    updated_at = EXCLUDED.updated_at;

-- name: UpdateSmithAvailability :exec
UPDATE smith_projections
SET availability = $2, updated_at = $3
WHERE identity_id = $1;

-- name: MarkSmithDeactivated :exec
UPDATE smith_projections
SET active = FALSE, availability = 'unavailable', updated_at = $2
WHERE identity_id = $1;

-- name: GetSmithProjectionByID :one
SELECT * FROM smith_projections WHERE identity_id = $1;

-- name: ListSmithProjectionsByIDs :many
SELECT * FROM smith_projections
WHERE identity_id = ANY($1::uuid[]);

-- name: ListSmithProjections :many
SELECT * FROM smith_projections
WHERE (sqlc.narg('active')::boolean IS NULL OR active = sqlc.narg('active'))
  AND (sqlc.narg('availability')::text IS NULL OR availability = sqlc.narg('availability'))
  AND (sqlc.narg('rank')::text IS NULL OR rank = sqlc.narg('rank'))
  AND (sqlc.narg('specialty')::text IS NULL OR sqlc.narg('specialty')::text = ANY(specialties))
ORDER BY display_name ASC;

-- name: InsertProcessedEvent :execrows
INSERT INTO processed_events (event_id, subject)
VALUES ($1, $2)
ON CONFLICT (event_id) DO NOTHING;

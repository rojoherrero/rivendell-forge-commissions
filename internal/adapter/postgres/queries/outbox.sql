-- name: InsertOutboxEvent :exec
INSERT INTO outbox_events (
    event_id, subject, payload, correlation_id, causation_id, traceparent, tracestate
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
);

-- name: LockPendingOutboxEvents :many
SELECT id, event_id, subject, payload, correlation_id, causation_id, traceparent, tracestate, attempts
FROM outbox_events
WHERE published_at IS NULL
  AND next_attempt_at <= NOW()
ORDER BY id ASC
LIMIT $1
FOR UPDATE SKIP LOCKED;

-- name: MarkOutboxEventPublished :exec
UPDATE outbox_events
SET published_at = NOW(), last_error = ''
WHERE id = $1;

-- name: RescheduleOutboxEvent :exec
UPDATE outbox_events
SET attempts = attempts + 1,
    next_attempt_at = $2,
    last_error = $3
WHERE id = $1;

-- published_at теперь отмечает принятие команды обработчиком записи.
ALTER TABLE recording_outbox
    ADD COLUMN attempts integer NOT NULL DEFAULT 0,
    ADD COLUMN failed_at timestamptz;

-- Старая отметка публикации не гарантирует, что воркер принял команду.
-- Повторяем только незавершённые переходы. Живой владелец сам видит stopping.
UPDATE recording_outbox AS o
SET published_at = NULL, claim_token = NULL, claimed_until = NULL
FROM record AS r
WHERE r.uuid = o.record_id AND o.published_at IS NOT NULL
  AND r.source_type = 'conference' AND r.transport_type = 'sfu'
  AND r.platform_conference_id = r.conference_id
  AND ((o.command_type = 'record.start' AND r.status = 'starting'
        AND (r.recorder_token IS NULL OR r.recorder_lease_until <= clock_timestamp()))
       OR (o.command_type = 'record.stop' AND r.status = 'stopping'));

DROP INDEX idx_recording_outbox_pending;
CREATE INDEX idx_recording_outbox_pending ON recording_outbox (id)
    WHERE published_at IS NULL AND failed_at IS NULL;

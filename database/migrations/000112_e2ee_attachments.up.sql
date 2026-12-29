-- AES-GCM appends a 16-byte authentication tag to the configured cleartext size.
ALTER TABLE conversation_attachments
    DROP CONSTRAINT conversation_attachments_size_check,
    ADD CONSTRAINT conversation_attachments_size_check CHECK (
        CASE WHEN filename = 'encrypted.bin' AND mime_type = 'application/octet-stream'
            THEN size BETWEEN 17 AND 104857616
            ELSE size BETWEEN 1 AND 104857600
        END
    );

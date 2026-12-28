-- the outbox: the events the use cases published, stored in their
-- transaction, until the relay publishes them to the broker
CREATE TABLE IF NOT EXISTS outbox (
    id CHAR(36) NOT NULL PRIMARY KEY,
    topic VARCHAR(255) NOT NULL,
    -- the text as the app wrote it, the body of the message (the JSON type
    -- would rewrite it)
    payload LONGTEXT NOT NULL,
    -- the id of the request or message that published the event, sent on
    -- in the message so its consumers log with it ('' when there was none)
    request_id VARCHAR(128) NOT NULL DEFAULT '',
{{- if .Tracing }}
    -- the W3C traceparent of the span that published the event, the parent
    -- of the span of its publishing ('' when there was none)
    trace_parent VARCHAR(55) NOT NULL DEFAULT '',
{{- end }}
    created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    published_at TIMESTAMP(6) NULL,
    -- the pending events, oldest first, and the published ones to delete
    INDEX idx_outbox_published_at_created_at (published_at, created_at)
);

-- the inbox: the messages each consumer processed, stored in the
-- transaction of its writes, so a redelivered message is processed once
CREATE TABLE IF NOT EXISTS inbox (
    message_id VARCHAR(255) NOT NULL,
    consumer VARCHAR(255) NOT NULL,
    processed_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (message_id, consumer),
    -- the old records are deleted after the retention
    INDEX idx_inbox_processed_at (processed_at)
);

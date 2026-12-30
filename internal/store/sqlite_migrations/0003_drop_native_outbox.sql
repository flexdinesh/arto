-- Desktop first-publish notices are native_notice River jobs enqueued in the
-- publish transaction (ADR 0030); the outbox table is gone. The preference
-- stays in native_publish_preferences.
DROP TABLE native_publish_outbox;

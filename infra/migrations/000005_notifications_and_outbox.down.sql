-- 000005_notifications_and_outbox.down.sql
DROP INDEX IF EXISTS idx_outbox_events_poll;
DROP TABLE IF EXISTS outbox_events;

DROP INDEX IF EXISTS idx_notification_deliveries_retry;
DROP TABLE IF EXISTS notification_deliveries;

DROP TRIGGER IF EXISTS trg_user_notification_preferences_updated_at ON user_notification_preferences;
DROP TABLE IF EXISTS user_notification_preferences;

DROP INDEX IF EXISTS idx_notifications_user_unread;
DROP INDEX IF EXISTS idx_notifications_user_created_desc;
DROP TABLE IF EXISTS notifications;

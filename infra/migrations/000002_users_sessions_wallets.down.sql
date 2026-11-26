-- 000002_users_sessions_wallets.down.sql
DROP TRIGGER IF EXISTS trg_wallets_updated_at ON wallets;
DROP TABLE IF EXISTS wallets;

DROP INDEX IF EXISTS idx_user_sessions_expires_at;
DROP INDEX IF EXISTS idx_user_sessions_active_user;
DROP TABLE IF EXISTS user_sessions;

DROP TRIGGER IF EXISTS trg_users_updated_at ON users;
DROP TABLE IF EXISTS users;

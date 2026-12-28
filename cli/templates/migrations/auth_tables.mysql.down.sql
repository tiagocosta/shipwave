-- Drop user_roles and tokens first because they hold foreign keys referencing users
-- (automatically drops all indexes associated with the tokens table)
DROP TABLE IF EXISTS admin_actions;
DROP TABLE IF EXISTS user_roles;
DROP TABLE IF EXISTS tokens;
DROP TABLE IF EXISTS users;

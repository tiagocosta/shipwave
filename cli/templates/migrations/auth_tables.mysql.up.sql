-- ==========================================================
-- 1. USERS TABLE (users)
-- ==========================================================
CREATE TABLE users (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    first_name VARCHAR(100) NOT NULL,
    last_name VARCHAR(100) NOT NULL,
    email VARCHAR(255) NOT NULL UNIQUE,
    user_active BOOLEAN NOT NULL DEFAULT FALSE,
    password VARCHAR(255) NOT NULL,
    -- when an admin blocked the user; NULL when it is not blocked
    blocked_at TIMESTAMP NULL DEFAULT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ==========================================================
-- 2. TOKENS TABLE (tokens)
-- Supports: 'auth', 'refresh', 'activation', 'password_reset'
-- ==========================================================
CREATE TABLE tokens (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    session_id CHAR(36) NULL,
    parent_id BIGINT UNSIGNED NULL,
    user_id BIGINT UNSIGNED NOT NULL,
    purpose VARCHAR(30) NOT NULL DEFAULT 'auth',
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    user_agent TEXT NOT NULL,
    ip_address VARCHAR(45) NOT NULL DEFAULT '',
    last_used_at TIMESTAMP NULL DEFAULT NULL,
    expires_at TIMESTAMP NOT NULL,
    revoked_at TIMESTAMP NULL DEFAULT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    -- Links the token to the user (deletes all tokens if the user is deleted)
    CONSTRAINT fk_tokens_user
        FOREIGN KEY (user_id)
        REFERENCES users (id)
        ON DELETE CASCADE,

    -- Links the access_token to the refresh_token that issued it
    CONSTRAINT fk_tokens_parent
        FOREIGN KEY (parent_id)
        REFERENCES tokens (id)
        ON DELETE CASCADE,

    -- Ensures only valid token purposes are stored (MySQL 8.0.16+ / MariaDB 10.2.1+)
    CONSTRAINT chk_tokens_purpose
        CHECK (purpose IN ('auth', 'refresh', 'activation', 'password_reset'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ==========================================================
-- 3. PERFORMANCE INDEXES
-- ==========================================================
-- Speeds up session lookups by user and purpose (e.g., RevokeAllByUserIDAndPurpose)
CREATE INDEX idx_tokens_user_id_purpose ON tokens (user_id, purpose);

-- Speeds up parent token lookups (e.g., Logout revoking the linked refresh_token)
CREATE INDEX idx_tokens_parent_id ON tokens (parent_id);

-- Speed up the periodic cleanup of the expired and the revoked tokens
-- (DeleteExpiredBefore): each batch reads only the rows it deletes
CREATE INDEX idx_tokens_expires_at ON tokens (expires_at);
CREATE INDEX idx_tokens_revoked_at ON tokens (revoked_at);

-- Speeds up session lookups by user and session (e.g., revoke active user sessions)
CREATE INDEX idx_tokens_user_session ON tokens (user_id, session_id);

-- ==========================================================
-- 4. USER ROLES TABLE (user_roles)
-- The roles of each user, such as 'admin'; none for a regular user. The
-- roles are checked by the app (domain.KnownRoles), so a new one needs no
-- migration.
-- ==========================================================
CREATE TABLE user_roles (
    user_id BIGINT UNSIGNED NOT NULL,
    role VARCHAR(50) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (user_id, role),

    -- Deletes the roles of a user with the user
    CONSTRAINT fk_user_roles_user
        FOREIGN KEY (user_id)
        REFERENCES users (id)
        ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ==========================================================
-- 5. ADMIN ACTIONS TABLE (admin_actions)
-- The audit trail of the admins: who did what to which user, written in the
-- transaction of the action. No foreign key: the record of a deletion
-- outlives the deleted user.
-- ==========================================================
CREATE TABLE admin_actions (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    actor_id BIGINT UNSIGNED NOT NULL,
    action VARCHAR(50) NOT NULL,
    target_id BIGINT UNSIGNED NOT NULL,
    details TEXT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,

    INDEX idx_admin_actions_actor_id (actor_id),
    INDEX idx_admin_actions_target_id (target_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

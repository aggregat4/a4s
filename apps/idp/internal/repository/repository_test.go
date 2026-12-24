package repository

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/aggregat4/a4s/pkg/migrations"

	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Databases from before sign-in required a verified address can hold access
// that was given to unverified users.
func TestMigrationEndsAccessOfUnverifiedUsers(t *testing.T) {
	dbUrl := CreateFileDbUrl(filepath.Join(t.TempDir(), "idp"))
	db, err := sql.Open("sqlite3", dbUrl)
	require.NoError(t, err)
	require.NoError(t, migrations.MigrateSchema(db, mymigrations[:7]))
	_, err = db.Exec(`
		INSERT INTO users (email, password, last_updated, is_verified) VALUES ('verified', 'p', 1, 1), ('unverified', 'p', 1, 0);
		INSERT INTO verification_tokens (token, email, type, created, expires) VALUES
			('old-link', 'unverified', 'registration', 1, 2), ('reset', 'verified', 'password_reset', 1, 2);
		INSERT INTO codes (code, email, client_id, redirect_uri, created) VALUES
			('verified-code', 'verified', 'c', 'r', 1), ('unverified-code', 'unverified', 'c', 'r', 1);
		INSERT INTO refresh_tokens (token_hash, token_hint_prefix, family_id, client_id, email, scopes, auth_time, created_at, expires_at) VALUES
			('a', 'a', 'a', 'c', 'verified', 'openid', 1, 1, 2), ('b', 'b', 'b', 'c', 'unverified', 'openid', 1, 1, 2);`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	var store Store
	require.NoError(t, store.InitAndVerifyDb(dbUrl))
	defer store.Close()

	link, err := store.FindVerificationToken("old-link")
	require.NoError(t, err)
	assert.Nil(t, link)
	reset, err := store.FindVerificationToken("reset")
	require.NoError(t, err)
	assert.NotNil(t, reset)

	for email, want := range map[string]int{"verified": 1, "unverified": 0} {
		refreshTokens, err := store.ListRefreshTokensByEmail(email)
		require.NoError(t, err)
		assert.Len(t, refreshTokens, want, email)
		var codes int
		require.NoError(t, store.db.QueryRow("SELECT count(*) FROM codes WHERE email = ?", email).Scan(&codes))
		assert.Equal(t, want, codes, email)
	}
}

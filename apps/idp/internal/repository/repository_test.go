package repository

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// newStore returns a store with the users "leaving" and "staying", who both
// have a row in every table that refers to users.
func newStore(t *testing.T) *Store {
	t.Helper()
	var store Store
	require.NoError(t, store.InitAndVerifyDb(CreateFileDbUrl(filepath.Join(t.TempDir(), "idp"))))
	t.Cleanup(func() { _ = store.Close() })
	for _, email := range []string{"leaving", "staying"} {
		require.NoError(t, store.CreateUser(email, "p"))
		user, err := store.FindUser(email)
		require.NoError(t, err)
		require.NoError(t, store.SetUserClaim(UserClaim{UserId: user.Id, ClaimName: "name", Value: email}))
		require.NoError(t, store.SaveCode(Code{Code: email, Email: email, ClientId: "c", RedirectUri: "r"}))
		require.NoError(t, store.CreateRefreshToken(RefreshToken{TokenHash: email, Email: email}))
		require.NoError(t, store.CreateVerificationToken(VerificationToken{Token: email, Email: email, Type: "registration"}))
	}
	return &store
}

func assertOnlyStayingIsLeft(t *testing.T, store *Store) {
	t.Helper()
	for _, table := range []string{"users", "user_claims", "codes", "refresh_tokens", "verification_tokens"} {
		var count int
		require.NoError(t, store.db.QueryRow("SELECT count(*) FROM "+table).Scan(&count))
		assert.Equal(t, 1, count, table)
	}
	user, err := store.FindUser("staying")
	require.NoError(t, err)
	assert.NotNil(t, user)
}

func TestDeletingAUserDeletesAllTheirData(t *testing.T) {
	store := newStore(t)
	require.NoError(t, store.DeleteUser("leaving"))
	assertOnlyStayingIsLeft(t, store)
}

func TestDeletingUnverifiedUsersDeletesAllTheirData(t *testing.T) {
	store := newStore(t)
	require.NoError(t, store.VerifyUser("staying"))
	require.NoError(t, store.DeleteUnverifiedUsers(-time.Hour))
	assertOnlyStayingIsLeft(t, store)
}

func TestDeletingAScopeDeletesItsClaims(t *testing.T) {
	store := newStore(t)
	require.NoError(t, store.DeleteScope("profile"))
	claims, err := store.ListScopeClaims("profile")
	require.NoError(t, err)
	assert.Empty(t, claims)
	claims, err = store.ListScopeClaims("email")
	require.NoError(t, err)
	assert.Len(t, claims, 2)
}

func TestNothingRefersToAUserWhoDoesNotExist(t *testing.T) {
	store := newStore(t)
	assert.Error(t, store.SetUserClaim(UserClaim{UserId: 99, ClaimName: "name"}))
	assert.Error(t, store.SaveCode(Code{Code: "x", Email: "nobody"}))
	assert.Error(t, store.CreateRefreshToken(RefreshToken{TokenHash: "x", Email: "nobody"}))
	assert.Error(t, store.CreateVerificationToken(VerificationToken{Token: "x", Email: "nobody"}))
}

// Deleting an account used to leave its claims behind.
func TestMigrationRemovesDataOfDeletedUsers(t *testing.T) {
	dbUrl := CreateFileDbUrl(filepath.Join(t.TempDir(), "idp"))
	db, err := sql.Open("sqlite3", strings.Replace(dbUrl, "_foreign_keys=on", "_foreign_keys=off", 1))
	require.NoError(t, err)
	require.NoError(t, migrations.MigrateSchema(db, mymigrations[:8]))
	_, err = db.Exec(`
		INSERT INTO users (id, email, password, last_updated, is_verified) VALUES (7, 'staying', 'p', 1, 1);
		INSERT INTO user_claims VALUES (7, 'name', 'Staying', 3), (8, 'name', 'Gone', 3);
		INSERT INTO codes VALUES ('a', 'staying', 'c', 'r', 4, 'openid email'), ('b', 'gone', 'c', 'r', 4, 'openid');
		INSERT INTO verification_tokens VALUES ('a', 'staying', 'registration', 5, 6, 'hash'), ('b', 'gone', 'registration', 5, 6, '');
		INSERT INTO refresh_tokens VALUES
			('a', 'pre', 'fam', 'c', 'staying', 'openid', 1, 2, 3, 4, NULL),
			('b', 'pre', 'fam', 'c', 'gone', 'openid', 1, 2, 3, 4, NULL);`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	var store Store
	require.NoError(t, store.InitAndVerifyDb(dbUrl))
	defer store.Close()
	assertOnlyStayingIsLeft(t, &store)

	claims, err := store.GetUserClaims(7)
	require.NoError(t, err)
	assert.Equal(t, []UserClaim{{UserId: 7, ClaimName: "name", Value: "Staying", CreatedAt: 3}}, claims)
	link, err := store.FindVerificationToken("a")
	require.NoError(t, err)
	assert.Equal(t, &VerificationToken{Token: "a", Email: "staying", Type: "registration", Created: 5, Expires: 6, HashedPassword: "hash"}, link)
	refreshTokens, err := store.ListRefreshTokensByEmail("staying")
	require.NoError(t, err)
	assert.Equal(t, []RefreshToken{{
		TokenHash: "a", TokenHintPrefix: "pre", FamilyId: "fam", ClientId: "c", Email: "staying", Scopes: "openid",
		AuthTime: 1, CreatedAt: 2, ExpiresAt: 3, RotatedAt: sql.NullInt64{Int64: 4, Valid: true},
	}}, refreshTokens)
	var scopes string
	require.NoError(t, store.db.QueryRow("SELECT scopes FROM codes WHERE code = 'a'").Scan(&scopes))
	assert.Equal(t, "openid email", scopes)
}

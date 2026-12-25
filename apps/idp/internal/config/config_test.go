package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/idp/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const example = "../../example-config.jsonc"

func TestEmailLimitsAreRead(t *testing.T) {
	config, err := Read(writeConfig(t,
		`"maxEmailsPerDay": 1000`, `"maxEmailsPerDay": 7`,
		`"maxEmailsPerAddress": 5`, `"maxEmailsPerAddress": 2`,
		`"backoffPeriod": 5`, `"backoffPeriod": 9`,
		`"blockPeriod": 24`, `"blockPeriod": 3`))
	require.NoError(t, err)
	assert.Equal(t, domain.EmailRateLimitConfiguration{
		MaxEmailsPerDay: 7, MaxEmailsPerAddress: 2, BackoffPeriod: 9 * time.Minute, BlockPeriod: 3 * time.Hour,
	}, config.EmailRateLimitConfig)
}

func TestSettingsAndDefaults(t *testing.T) {
	config, err := Read(writeConfig(t, `"serverport": 8080,`, "",
		`"accesstokenvalidityminutes": 5,`, "", `"refreshtokeninactivityvalidityhours": 168`, "",
		`"unverifiedusermaxage": 24,`, "", `"cleanupinterval": 1`, "",
		`"maxEmailsPerDay": 1000,`, "", `"maxEmailsPerAddress": 5,`, "", `"backoffPeriod": 5,`, "", `"blockPeriod": 24`, "",
		`"maxNumber": 100000,`, "", `"saltLength": 12`, ""))
	require.NoError(t, err)
	assert.Equal(t, 1323, config.ServerPort)
	assert.Equal(t, "http://localhost:8080", config.JwtConfig.Issuer)
	assert.Equal(t, domain.TokenConfiguration{AccessTokenValidityMinutes: 5, RefreshTokenInactivityValidityHours: 168}, config.TokenConfig)
	assert.Equal(t, domain.CleanupConfiguration{UnverifiedUserMaxAge: 24 * time.Hour, CleanupInterval: time.Hour}, config.CleanupConfig)
	assert.Equal(t, domain.EmailRateLimitConfiguration{MaxEmailsPerDay: 1000, MaxEmailsPerAddress: 5, BackoffPeriod: 5 * time.Minute, BlockPeriod: 24 * time.Hour}, config.EmailRateLimitConfig)
	assert.Equal(t, domain.AltchaConfiguration{HMACKey: "your-secret-hmac-key-here", MaxNumber: 100000, SaltLength: 12}, config.AltchaConfig)
	assert.Equal(t, domain.Client{
		Id: "example-client", BasicAuthSecret: "your-client-secret-here",
		RedirectUris: []string{"http://localhost:8081/callback", "https://yourdomain.com/callback"},
	}, config.RegisteredClients["example-client"])
	assert.True(t, config.SMTPConfig.UseTLS)
}

func TestMissingSettingsAreListed(t *testing.T) {
	_, err := Read(writeConfig(t, `"baseurl": "http://localhost:8080",`, "", `"useTls": true`, "", `"cleanupinterval": 1`, `"cleanupinterval": 0`))
	require.Error(t, err)
	for _, want := range []string{"baseurl is required", "smtp.useTls is required", "cleanup.cleanupinterval must be more than 0"} {
		assert.ErrorContains(t, err, want)
	}
}

func TestUnknownSettingsAreNamedButAccepted(t *testing.T) {
	path := writeConfig(t, `"serverport": 8080,`, `"serverport": 8080, "serverreadtimeoutseconds": 5,`)
	_, err := Read(path)
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.ErrorContains(t, findUnknown(data), "serverreadtimeoutseconds")
}

func TestExampleFilesHaveOnlyKnownSettings(t *testing.T) {
	for _, path := range []string{
		example, "../../demo/demo-openidprovider-config.json",
		"../../../../deploy/config/openidprovider/openidprovider.json.example",
	} {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.NoError(t, findUnknown(data), path)
	}
}

// writeConfig writes the example configuration with keys that exist, and with
// each first text of a pair replaced by the second.
func writeConfig(t *testing.T, replacements ...string) string {
	t.Helper()
	dir := t.TempDir()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	write := func(name string, content []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, content, 0o600))
		return path
	}
	private := write("private.pem", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	replacements = append(replacements,
		`: "private.pem"`, `: "`+private+`"`,
		`: "public.pem"`, `: "`+write("public.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}))+`"`)

	data, err := os.ReadFile(example)
	require.NoError(t, err)
	content := string(data)
	for i := 0; i < len(replacements); i += 2 {
		require.Equal(t, 1, strings.Count(content, replacements[i]), replacements[i])
		content = strings.Replace(content, replacements[i], replacements[i+1], 1)
	}
	return write("config.json", []byte(content))
}

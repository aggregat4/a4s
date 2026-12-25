// Package config reads the configuration file of the OpenID Provider.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/aggregat4/a4s/apps/idp/internal/domain"
	"github.com/aggregat4/a4s/apps/idp/internal/logging"
	"github.com/aggregat4/a4s/pkg/crypto"
	"github.com/hjson/hjson-go/v4"
)

var logger = logging.ForComponent("internal.config")

// file is the configuration file, which example-config.jsonc documents. Names
// match in any case.
type file struct {
	DatabaseFilename      string
	ServerPort            int
	BaseURL               string
	PrivateKeyPemFilename string
	PublicKeyPemFilename  string
	RegisteredClients     []struct {
		ID              string
		BasicAuthSecret string
		RedirectURIs    []string
	}
	JWT struct {
		IDTokenValidityMinutes              int
		AccessTokenValidityMinutes          int
		RefreshTokenInactivityValidityHours int
	}
	Cleanup struct {
		UnverifiedUserMaxAge int // hours
		CleanupInterval      int // hours
	}
	SMTP struct {
		Host      string
		Port      int
		Username  string
		Password  string
		FromEmail string
		FromName  string
		UseTLS    *bool
	}
	EmailRateLimit struct {
		MaxEmailsPerDay     int
		MaxEmailsPerAddress int
		BackoffPeriod       int // minutes
		BlockPeriod         int // hours
	}
	MockEmailDemoServerURL string `json:"mock_email_demo_server_url"`
	Altcha                 domain.AltchaConfiguration
}

func defaults() file {
	var f file
	f.ServerPort = 1323
	f.JWT.AccessTokenValidityMinutes = 5
	f.JWT.RefreshTokenInactivityValidityHours = 7 * 24
	f.Cleanup.UnverifiedUserMaxAge = 24
	f.Cleanup.CleanupInterval = 1
	f.EmailRateLimit.MaxEmailsPerDay = 1000
	f.EmailRateLimit.MaxEmailsPerAddress = 5
	f.EmailRateLimit.BackoffPeriod = 5
	f.EmailRateLimit.BlockPeriod = 24
	f.Altcha.MaxNumber = 100000
	f.Altcha.SaltLength = 12
	return f
}

// DefaultPath is where the configuration is without a -config flag.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "openidprovider.json"
	}
	return filepath.Join(dir, "openidprovider", "openidprovider.json")
}

// Read reads the configuration file, which is HJSON: JSON that may have
// comments and trailing commas.
func Read(path string) (domain.Configuration, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return domain.Configuration{}, err
	}
	f := defaults()
	if err := hjson.Unmarshal(data, &f); err != nil {
		return domain.Configuration{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := findUnknown(data); err != nil {
		logging.Warn(logger, "{Path} has a setting that has no effect: {Error}", path, err)
	}
	if err := f.validate(); err != nil {
		return domain.Configuration{}, fmt.Errorf("%s: %w", path, err)
	}

	config := domain.Configuration{
		DatabaseFilename:  f.DatabaseFilename,
		ServerPort:        f.ServerPort,
		BaseUrl:           f.BaseURL,
		RegisteredClients: make(map[domain.ClientId]domain.Client),
		JwtConfig: domain.JwtConfiguration{
			Issuer:                 f.BaseURL,
			IdTokenValidityMinutes: f.JWT.IDTokenValidityMinutes,
		},
		TokenConfig: domain.TokenConfiguration{
			AccessTokenValidityMinutes:          f.JWT.AccessTokenValidityMinutes,
			RefreshTokenInactivityValidityHours: f.JWT.RefreshTokenInactivityValidityHours,
		},
		SMTPConfig: domain.SMTPConfiguration{
			Host:      f.SMTP.Host,
			Port:      f.SMTP.Port,
			Username:  f.SMTP.Username,
			Password:  f.SMTP.Password,
			FromEmail: f.SMTP.FromEmail,
			FromName:  f.SMTP.FromName,
			UseTLS:    *f.SMTP.UseTLS,
		},
		EmailRateLimitConfig: domain.EmailRateLimitConfiguration{
			MaxEmailsPerDay:     f.EmailRateLimit.MaxEmailsPerDay,
			MaxEmailsPerAddress: f.EmailRateLimit.MaxEmailsPerAddress,
			BackoffPeriod:       time.Duration(f.EmailRateLimit.BackoffPeriod) * time.Minute,
			BlockPeriod:         time.Duration(f.EmailRateLimit.BlockPeriod) * time.Hour,
		},
		CleanupConfig: domain.CleanupConfiguration{
			UnverifiedUserMaxAge: time.Duration(f.Cleanup.UnverifiedUserMaxAge) * time.Hour,
			CleanupInterval:      time.Duration(f.Cleanup.CleanupInterval) * time.Hour,
		},
		MockEmailDemoServerURL: f.MockEmailDemoServerURL,
		AltchaConfig:           f.Altcha,
	}
	for _, client := range f.RegisteredClients {
		config.RegisteredClients[client.ID] = domain.Client{
			Id:              client.ID,
			RedirectUris:    client.RedirectURIs,
			BasicAuthSecret: client.BasicAuthSecret,
		}
	}
	if config.JwtConfig.PrivateKey, err = crypto.ReadRSAPrivateKey(f.PrivateKeyPemFilename); err != nil {
		return domain.Configuration{}, fmt.Errorf("private key: %w", err)
	}
	if config.JwtConfig.PublicKey, err = crypto.ReadRSAPublicKey(f.PublicKeyPemFilename); err != nil {
		return domain.Configuration{}, fmt.Errorf("public key: %w", err)
	}
	return config, nil
}

// findUnknown returns an error that names a setting the server does not know,
// such as a misspelled one.
func findUnknown(data []byte) error {
	options := hjson.DefaultDecoderOptions()
	options.DisallowUnknownFields = true
	return hjson.UnmarshalWithOptions(data, new(file), options)
}

func (f *file) validate() error {
	var errs []error
	require := func(name string, ok bool) {
		if !ok {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	require("databasefilename", f.DatabaseFilename != "")
	require("baseurl", f.BaseURL != "")
	require("privatekeypemfilename", f.PrivateKeyPemFilename != "")
	require("publickeypemfilename", f.PublicKeyPemFilename != "")
	require("registeredclients", f.RegisteredClients != nil)
	for i, client := range f.RegisteredClients {
		require(fmt.Sprintf("registeredclients[%d].id", i), client.ID != "")
		require(fmt.Sprintf("registeredclients[%d].basicauthsecret", i), client.BasicAuthSecret != "")
		require(fmt.Sprintf("registeredclients[%d].redirecturis", i), len(client.RedirectURIs) > 0)
	}
	require("smtp.host", f.SMTP.Host != "")
	require("smtp.port", f.SMTP.Port != 0)
	require("smtp.username", f.SMTP.Username != "")
	require("smtp.password", f.SMTP.Password != "")
	require("smtp.fromEmail", f.SMTP.FromEmail != "")
	require("smtp.fromName", f.SMTP.FromName != "")
	require("smtp.useTls", f.SMTP.UseTLS != nil)

	positive := func(name string, n int) {
		if n <= 0 {
			errs = append(errs, fmt.Errorf("%s must be more than 0", name))
		}
	}
	positive("jwt.idtokenvalidityminutes", f.JWT.IDTokenValidityMinutes)
	positive("jwt.accesstokenvalidityminutes", f.JWT.AccessTokenValidityMinutes)
	positive("jwt.refreshtokeninactivityvalidityhours", f.JWT.RefreshTokenInactivityValidityHours)
	positive("cleanup.unverifiedusermaxage", f.Cleanup.UnverifiedUserMaxAge)
	positive("cleanup.cleanupinterval", f.Cleanup.CleanupInterval)
	positive("emailRateLimit.backoffPeriod", f.EmailRateLimit.BackoffPeriod)
	positive("emailRateLimit.blockPeriod", f.EmailRateLimit.BlockPeriod)
	return errors.Join(errs...)
}

package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"

	"github.com/aggregat4/a4s/apps/idp/internal/config"
	"github.com/aggregat4/a4s/apps/idp/internal/logging"
	"github.com/aggregat4/a4s/apps/idp/internal/repository"
	"github.com/aggregat4/a4s/apps/idp/internal/server"
	"github.com/aggregat4/a4s/apps/idp/pkg/email"
)

var logger = logging.ForComponent("cmd.server")

func main() {

	var configFileLocation string
	flag.StringVar(&configFileLocation, "config", config.DefaultPath(), "The location of the configuration file")
	var checkOnly bool
	flag.BoolVar(&checkOnly, "check", false, "Check the configuration file and exit")
	flag.Parse()

	config, err := config.Read(configFileLocation)
	if err != nil {
		logging.Fatal(logger, "Error reading the configuration: {Error}", err)
	}
	if checkOnly {
		logging.Info(logger, "{Path} is valid", configFileLocation)
		return
	}

	var store repository.Store
	err = store.InitAndVerifyDb(repository.DatabasePath(config.DatabaseFilename))
	if err != nil {
		logging.Fatal(logger, "Error initializing database: {Error}", err)
	}
	defer store.Close()

	// Initialize email sender
	var emailSender email.EmailSender
	if config.MockEmailDemoServerURL != "" {
		logging.Info(logger, "Using mock email sender with demo server URL {DemoServerURL}", config.MockEmailDemoServerURL)
		emailSender = email.NewMockEmailSender(config.MockEmailDemoServerURL)
	} else {
		logging.Info(logger, "Using SMTP email sender")
		emailSender = email.NewEmailService(config.SMTPConfig, config.EmailRateLimitConfig, &store)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = server.RunServer(ctx, server.Controller{
		Store:           &store,
		Config:          config,
		EmailService:    emailSender,
		CaptchaVerifier: server.NewAltchaVerifier(config.AltchaConfig),
	})
	if err != nil {
		logging.Fatal(logger, "Server failed: {Error}", err)
	}
	logging.Info(logger, "Server stopped")
}

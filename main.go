package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SR-G/argweave"
	"github.com/SR-G/sul"
	"github.com/labstack/echo/v5"
	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
	"github.com/SR-G/bbox-exporter-ng/internal/config"
	"github.com/SR-G/bbox-exporter-ng/internal/exporter"
	"github.com/SR-G/bbox-exporter-ng/internal/homeassistant"
)

func main() {
	if err := run(); err != nil {
		logger := zerolog.New(os.Stderr)
		logger.Error().Err(err).Msg("bbox-exporter-ng stopped")
		os.Exit(1)
	}
}

func run() error {
	version := sul.NewVersion("bbox-exporter-ng")
	cfg := config.Config{}
	parser, err := argweave.New(&cfg, argweave.AppConfig{
		Name:        "bbox-exporter-ng",
		Version:     version.GetVersion(),
		Description: "Prometheus and JSON exporter for Bouygues Telecom Bbox routers.",
	})
	if err != nil {
		return err
	}
	command, err := parser.Parse(os.Args[1:])
	if err != nil {
		return err
	}
	switch command {
	case argweave.COMMAND_HELP:
		_, err = os.Stdout.Write([]byte(parser.GenerateHelp()))
		return err
	case argweave.COMMAND_VERSION:
		_, err = os.Stdout.Write([]byte(parser.Version() + "\n"))
		return err
	case argweave.COMMAND_PRINT_CONFIG:
		var output []byte
		output, err = parser.ConfigJSON()
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(append(output, '\n'))
		return err
	}

	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.RFC3339}).With().Timestamp().Logger()
	resolvedConfig, err := parser.ConfigJSON()
	if err != nil {
		return err
	}
	logger.Info().Str("version", version.String()).RawJSON("config", resolvedConfig).Msg("starting exporter")

	resolveContext, cancelResolve := context.WithTimeout(context.Background(), 5*time.Second)
	dialIP, usedFallback, err := config.SelectDialIP(
		resolveContext,
		cfg.BoxURL,
		cfg.AddressOverride,
		cfg.FallbackAddress,
		net.DefaultResolver.LookupHost,
	)
	cancelResolve()
	if err != nil {
		return err
	}
	if usedFallback {
		logger.Warn().Str("box_url", cfg.BoxURL).Str("fallback_address", dialIP).
			Msg("Bbox hostname could not be resolved; using fallback address")
	}

	client, err := bbox.NewClient(bbox.ClientConfig{
		BaseURL:        cfg.BoxURL,
		Password:       cfg.BoxPassword,
		DialIP:         dialIP,
		TLSInsecure:    cfg.TLSInsecure,
		RequestTimeout: cfg.ScrapeTimeoutDuration(),
	})
	if err != nil {
		return err
	}
	defer client.Close()

	store := exporter.NewStore()
	collector, registry, err := exporter.NewCollector(store, logger)
	if err != nil {
		return err
	}
	_ = collector

	capture := exporter.NewCaptureFunc(client, cfg.Profile, cfg.EndpointConcurrency, logger)
	serviceContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var publisher *homeassistant.Publisher
	if cfg.MQTTEnabled {
		publisher = homeassistant.NewPublisher(homeassistant.Config{
			Broker: cfg.MQTTBroker, Username: cfg.MQTTUsername, Password: cfg.MQTTPassword,
			DeviceID: cfg.MQTTDeviceID, DiscoveryPrefix: cfg.MQTTDiscoveryPrefix,
			Interval: cfg.PollIntervalDuration(), CaptureTimeout: cfg.ScrapeTimeoutDuration(),
			Version: version.GetVersion(),
		}, logger)
		defer publisher.Close()
		publisher.Start()
	}
	var onCapture func(exporter.Snapshot)
	if publisher != nil {
		onCapture = publisher.Publish
	}
	poller := exporter.NewPoller(serviceContext, store, capture, exporter.PollerConfig{
		Interval:       cfg.PollIntervalDuration(),
		IdleTimeout:    cfg.IdleTimeoutDuration(),
		CaptureTimeout: cfg.ScrapeTimeoutDuration(),
		DemandDriven:   cfg.DemandDriven && !cfg.MQTTEnabled,
		OnCapture:      onCapture,
	}, logger)
	defer poller.Close()
	if cfg.MQTTEnabled {
		go func() {
			if _, err := poller.Request(serviceContext); err != nil && serviceContext.Err() == nil {
				logger.Error().Err(err).Msg("could not start Bbox polling for MQTT")
			}
		}()
	}
	httpAPI := exporter.NewHTTPServer(poller, store, registry, exporter.HTTPConfig{
		MetricsPath: cfg.MetricsPath,
		JSONPath:    cfg.JSONPath,
		AuthToken:   cfg.AuthToken,
	}, logger).Handler()

	logger.Info().Str("address", cfg.MetricsAddress).Str("metrics_path", cfg.MetricsPath).Str("json_path", cfg.JSONPath).Msg("HTTP server listening")
	startConfig := echo.StartConfig{
		Address:         cfg.MetricsAddress,
		HideBanner:      true,
		HidePort:        true,
		GracefulTimeout: 10 * time.Second,
		BeforeServeFunc: func(server *http.Server) error {
			server.ReadHeaderTimeout = 5 * time.Second
			server.WriteTimeout = cfg.ScrapeTimeoutDuration() + 10*time.Second
			server.IdleTimeout = 60 * time.Second
			return nil
		},
	}
	err = startConfig.Start(serviceContext, httpAPI)
	stop()
	if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

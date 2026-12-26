package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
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
	if cfg.RetrieveSamples || cfg.CompareSamples {
		logger.Info().RawJSON("config", resolvedConfig).Msg("running Bbox sample tools")
		return runSampleModes(cfg, logger)
	}
	if cfg.BoxPassword == "" {
		return errors.New("BBOX_EXPORTER_BOX_PASSWORD is required")
	}
	logger.Info().Str("version", version.String()).RawJSON("config", resolvedConfig).Msg("starting exporter")

	client, err := newRouterClient(cfg, logger)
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

func runSampleModes(cfg config.Config, logger zerolog.Logger) error {
	var operationErrors []error
	if cfg.RetrieveSamples {
		if cfg.BoxPassword == "" {
			operationErrors = append(operationErrors, errors.New("BBOX_EXPORTER_BOX_PASSWORD is required to retrieve router samples"))
		} else {
			client, err := newRouterClient(cfg, logger)
			if err != nil {
				operationErrors = append(operationErrors, err)
			} else {
				captureContext, cancel := context.WithTimeout(context.Background(), cfg.ScrapeTimeoutDuration())
				capture := client.CaptureSamples(captureContext, cfg.EndpointConcurrency)
				cancel()
				client.Close()

				directory, err := bbox.WriteSampleCapture(cfg.SamplesDir, capture)
				if err != nil {
					operationErrors = append(operationErrors, err)
				} else {
					fmt.Fprintf(os.Stdout, "Saved router samples to %s\n", directory)
				}
				requiredEndpoints := make(map[string]bool, len(bbox.METRIC_ENDPOINTS))
				for _, endpoint := range bbox.METRIC_ENDPOINTS {
					requiredEndpoints[endpoint.Name] = true
				}
				failedEndpoints := 0
				for _, endpoint := range capture.Endpoints {
					if endpoint.Up {
						continue
					}
					event := logger.Warn()
					message := "optional Bbox sample endpoint request failed"
					if requiredEndpoints[endpoint.Name] {
						failedEndpoints++
						event = logger.Error()
						message = "Bbox sample request failed"
					}
					event.Str("endpoint", endpoint.Name).Str("reason", endpoint.Error).Msg(message)
				}
				if failedEndpoints > 0 {
					operationErrors = append(operationErrors, fmt.Errorf("%d required router endpoints failed during sample retrieval", failedEndpoints))
				}
			}
		}
	}

	if cfg.CompareSamples {
		if err := compareSamples(cfg.SamplesDir); err != nil {
			operationErrors = append(operationErrors, err)
		}
	}
	return errors.Join(operationErrors...)
}

func compareSamples(root string) error {
	sets, err := bbox.LoadSampleSets(root)
	if err != nil {
		return err
	}

	writer := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(writer, "SAMPLE\tPROFILE\tMANUFACTURER\tMODEL\tMODEL CLASS\tFIRMWARE\tAPI\tHW REV\tSERIAL\tRESULT")
	failedComparisons := 0
	type comparisonDetails struct {
		sample  string
		profile string
		result  bbox.ProfileCompatibility
	}
	var details []comparisonDetails
	for _, set := range sets {
		samplePath, err := filepath.Rel(root, set.Directory)
		if err != nil {
			return fmt.Errorf("format sample path: %w", err)
		}
		for _, result := range bbox.CompareSampleSet(set) {
			summary := "100% compatible"
			if len(result.Warnings) > 0 {
				summary = "100% compatible (firmware unvalidated)"
			}
			if !result.Compatible {
				failedComparisons++
				summary = fmt.Sprintf("%d errors", len(result.Issues))
			}
			fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				tableCell(samplePath), tableCell(result.ProfileID), tableCell(set.Identity.Manufacturer), tableCell(set.Identity.Model),
				tableCell(set.Identity.ModelClass), tableCell(set.Identity.Firmware), tableCell(set.Identity.APIVersion),
				tableCell(set.Identity.HardwareRevision), tableCell(set.Identity.SerialNumber), summary)
			details = append(details, comparisonDetails{sample: samplePath, profile: result.ProfileID, result: result})
		}
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("write sample comparison table: %w", err)
	}
	for _, detail := range details {
		if len(detail.result.Warnings) > 0 {
			fmt.Fprintf(os.Stdout, "\nWarnings for %s against %s:\n", detail.sample, detail.profile)
			for _, warning := range detail.result.Warnings {
				fmt.Fprintf(os.Stdout, "- %s\n", warning)
			}
		}
		if detail.result.Compatible {
			continue
		}
		fmt.Fprintf(os.Stdout, "\nDifferences for %s against %s:\n", detail.sample, detail.profile)
		for _, issue := range detail.result.Issues {
			fmt.Fprintf(os.Stdout, "- %s\n", issue)
		}
	}
	if failedComparisons > 0 {
		return fmt.Errorf("%d profile comparisons reported compatibility errors", failedComparisons)
	}
	return nil
}

func tableCell(value string) string {
	return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(value)
}

func newRouterClient(cfg config.Config, logger zerolog.Logger) (*bbox.Client, error) {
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
		return nil, err
	}
	if usedFallback {
		logger.Warn().Str("box_url", cfg.BoxURL).Str("fallback_address", dialIP).
			Msg("Bbox hostname could not be resolved; using fallback address")
	}
	return bbox.NewClient(bbox.ClientConfig{
		BaseURL:        cfg.BoxURL,
		Password:       cfg.BoxPassword,
		DialIP:         dialIP,
		TLSInsecure:    cfg.TLSInsecure,
		RequestTimeout: cfg.ScrapeTimeoutDuration(),
	})
}

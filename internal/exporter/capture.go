package exporter

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
)

type CaptureFunc func(context.Context) Snapshot

func NewCaptureFunc(client *bbox.Client, profileOverride string, endpointConcurrency int, logger zerolog.Logger) CaptureFunc {
	return func(ctx context.Context) Snapshot {
		started := time.Now()
		capture := client.Capture(ctx, endpointConcurrency)
		identity, identityWarnings := bbox.IdentifyDeviceWithWarnings(capture.Responses["device"])
		profile, profileErr := bbox.SelectProfile(identity, profileOverride)
		// F@st5688b does not report its manufacturer; its web UI infers it from the model.
		if identity.Manufacturer == "" {
			identity.Manufacturer = profile.Manufacturer
		}

		snapshot := Snapshot{
			CapturedAt:      time.Now().UTC(),
			DurationSeconds: time.Since(started).Seconds(),
			Device:          identity,
			Endpoints:       capture.Endpoints,
			Warnings:        identityWarnings,
			Metrics: []bbox.MetricSample{{
				Name:  "bbox_device_info",
				Value: 1,
				Labels: map[string]string{
					"manufacturer":      identity.Manufacturer,
					"model":             identity.Model,
					"model_class":       identity.ModelClass,
					"firmware":          identity.Firmware,
					"api_version":       identity.APIVersion,
					"hardware_revision": identity.HardwareRevision,
					"serial_number":     identity.SerialNumber,
				},
			}},
		}
		logFieldWarnings(logger, identityWarnings)
		if profileErr != nil {
			snapshot.Errors = append(snapshot.Errors, profileErr.Error())
			logger.Error().Err(profileErr).Str("model", identity.Model).Str("firmware", identity.Firmware).Msg("unsupported Bbox profile")
		} else {
			normalized := bbox.Normalize(capture, profile)
			snapshot.Profile = normalized.Profile
			snapshot.hostsListAvailable = normalized.HostsListAvailable
			snapshot.Metrics = append(snapshot.Metrics, normalized.Metrics...)
			snapshot.Warnings = append(snapshot.Warnings, normalized.Warnings...)
			logFieldWarnings(logger, normalized.Warnings)
		}
		snapshot.Metrics[0].Labels["profile"] = snapshot.Profile
		failedEndpoints := 0
		for _, endpoint := range capture.Endpoints {
			if !endpoint.Up {
				failedEndpoints++
				snapshot.Errors = append(snapshot.Errors, endpoint.Name+": "+endpoint.Error)
				logger.Error().Str("endpoint", endpoint.Name).Str("reason", endpoint.Error).Msg("Bbox endpoint request failed")
			}
		}
		snapshot.Up = profileErr == nil && len(snapshot.Errors) == 0
		if !snapshot.Up {
			logger.Warn().
				Int("failed_endpoints", failedEndpoints).
				Bool("profile_supported", profileErr == nil).
				Int("normalization_warnings", len(snapshot.Warnings)).
				Msg("Bbox metrics collection was partial")
		} else {
			logger.Debug().Str("profile", snapshot.Profile).Int("samples", len(snapshot.Metrics)).Msg("Bbox metrics collection completed")
		}
		return snapshot
	}
}

func logFieldWarnings(logger zerolog.Logger, warnings []string) {
	for _, warning := range warnings {
		field, reason, found := strings.Cut(warning, ": ")
		event := logger.Error()
		if found {
			event.Str("field", field).Str("reason", reason)
		} else {
			event.Str("detail", warning)
		}
		event.Msg("Bbox response field could not be normalized")
	}
}

package exporter

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
)

type CaptureFunc func(context.Context) Snapshot

func NewCaptureFunc(client *bbox.Client, profileOverride string, endpointConcurrency int, logger zerolog.Logger) CaptureFunc {
	var selectionMu sync.Mutex
	var lastSelection string
	return func(ctx context.Context) Snapshot {
		started := time.Now()
		capture := client.Capture(ctx, endpointConcurrency)
		identity, identityWarnings := bbox.IdentifyDeviceWithWarnings(capture.Responses["device"])
		selection, profileErr := bbox.SelectProfile(identity, profileOverride)
		profile := selection.Profile
		// F@st5688b does not report its manufacturer; its web UI infers it from the model.
		if identity.Manufacturer == "" {
			identity.Manufacturer = profile.Manufacturer
		}

		snapshot := Snapshot{
			CapturedAt:             time.Now().UTC(),
			DurationSeconds:        time.Since(started).Seconds(),
			Device:                 identity,
			Profile:                profile.ID,
			ProfileSelectionStatus: selection.Status,
			Endpoints:              capture.Endpoints,
			Warnings:               identityWarnings,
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
			selectionMu.Lock()
			lastSelection = ""
			selectionMu.Unlock()
			snapshot.Errors = append(snapshot.Errors, profileErr.Error())
			logger.Error().Err(profileErr).Str("model", identity.Model).Str("firmware", identity.Firmware).
				Str("profile_selection_status", string(selection.Status)).Msg("unsupported Bbox profile")
		} else {
			selectionMu.Lock()
			selectionKey := fmt.Sprintf("%q %q %q %q %q", identity.Model, identity.Firmware, profile.ID, selection.Status, selection.MatchedFirmware)
			if selectionKey != lastSelection {
				event := logger.Info()
				message := "Bbox profile selected"
				if selection.Status == bbox.PROFILE_FALLBACK || selection.Status == bbox.PROFILE_FIRMWARE_UNKNOWN {
					event = logger.Warn()
					message = "Bbox profile selected without validated firmware compatibility"
				}
				event.Str("model", identity.Model).Str("firmware", identity.Firmware).
					Str("profile", profile.ID).Str("profile_selection_status", string(selection.Status)).
					Str("matched_firmware", selection.MatchedFirmware).Msg(message)
				lastSelection = selectionKey
			}
			selectionMu.Unlock()
			switch selection.Status {
			case bbox.PROFILE_FALLBACK:
				snapshot.Warnings = append(snapshot.Warnings, fmt.Sprintf("firmware %q is unvalidated; using profile %q validated for firmware %q", identity.Firmware, profile.ID, selection.MatchedFirmware))
			case bbox.PROFILE_FIRMWARE_UNKNOWN:
				snapshot.Warnings = append(snapshot.Warnings, fmt.Sprintf("firmware is missing; compatibility with profile %q is unvalidated", profile.ID))
			}
			normalized := bbox.Normalize(capture, profile)
			snapshot.Profile = normalized.Profile
			snapshot.hostsListAvailable = normalized.HostsListAvailable
			snapshot.Metrics = append(snapshot.Metrics, normalized.Metrics...)
			snapshot.Warnings = append(snapshot.Warnings, normalized.Warnings...)
			logFieldWarnings(logger, normalized.Warnings)
		}
		snapshot.Metrics[0].Labels["profile"] = snapshot.Profile
		snapshot.Metrics[0].Labels["profile_selection_status"] = string(snapshot.ProfileSelectionStatus)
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
